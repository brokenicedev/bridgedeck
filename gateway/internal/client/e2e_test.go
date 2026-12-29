package client

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"bridgedeck/gateway/internal/gateway"
	"bridgedeck/gateway/internal/keys"
	"bridgedeck/gateway/internal/relay"

	"golang.org/x/net/dns/dnsmessage"
)

const token = "test-token-test-token-test-token"

// world is a relay, a gateway and a fake customer network where
// 192.168.1.50 is the web app and 192.168.0.231 the DNS server.
type world struct {
	url    string
	gw     *gateway.Gateway
	vpnUp  atomic.Bool
	relay  *httptest.Server
	big    []byte
	dialed sync.Map
	lines  sync.Map
	key    keys.Key
	codes  sync.Map // Mac name to code, read from the PC's screen
}

var shown = regexp.MustCompile(`(?s)"(.+)" vuole.*\s([2-9A-Z]{4}-[2-9A-Z]{4})\s`)

func (w *world) log(f string, a ...any) {
	if m := shown.FindStringSubmatch(fmt.Sprintf(f, a...)); m != nil {
		w.codes.Store(m[1], m[2])
	}
}

func (w *world) urls() []string { return []string{w.url} }

// ask requests a code and reads it on the PC.
func (w *world) ask(t *testing.T, priv keys.Key, name string) string {
	t.Helper()
	if err := Ask(t.Context(), w.urls, priv, w.key.Public(), name); err != nil {
		t.Fatal(err)
	}
	code, _ := w.codes.Load(name)
	return code.(string)
}

// dropLines cuts every connection to the relay.
func (w *world) dropLines() {
	w.lines.Range(func(c, _ any) bool { c.(net.Conn).Close(); w.lines.Delete(c); return true })
}

func newWorld(t *testing.T) *world {
	w := &world{big: make([]byte, 5<<20)}
	rand.Read(w.big)
	w.vpnUp.Store(true)
	w.key = keys.NewPrivate()
	w.relay = httptest.NewServer(relay.New(token, t.Logf))
	t.Cleanup(w.relay.Close)
	w.url = "ws://" + w.slowLine(t, w.relay.Listener.Addr().String()) + "/relay"

	web := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			io.Copy(rw, r.Body)
			return
		}
		rw.Write(w.big)
	}))
	t.Cleanup(web.Close)
	dns := fakeDNS(t)

	v := gateway.VPN{ID: "test", Connected: true, Domain: "cliente.local",
		Networks: []netip.Prefix{netip.MustParsePrefix("192.168.0.0/24"), netip.MustParsePrefix("192.168.1.0/24")},
		DNS:      []netip.Addr{netip.MustParseAddr("192.168.0.231")},
	}
	host := []netip.Addr{netip.MustParseAddr("192.168.1.15")}
	ctx, cancel := context.WithCancel(context.Background())
	var err error
	w.gw, err = gateway.New(gateway.Options{Name: "PC", RelayURL: w.url, Token: token, Path: filepath.Join(t.TempDir(), "gw.json"),
		State: gateway.State{PrivateKey: w.key}, Log: w.log,
		Detector: func() (gateway.Scan, error) {
			if w.vpnUp.Load() {
				return gateway.Scan{VPNs: []gateway.VPN{v}, HostIPs: host}, nil
			}
			return gateway.Scan{HostIPs: host}, nil
		},
		Dial: func(ctx context.Context, network string, _ netip.Addr, dst netip.AddrPort) (net.Conn, error) {
			w.dialed.Store(network+" "+dst.String(), true)
			var d net.Dialer
			switch network + " " + dst.String() {
			case "tcp 192.168.1.50:80":
				return d.DialContext(ctx, "tcp", web.Listener.Addr().String())
			case "udp 192.168.0.231:53":
				return d.DialContext(ctx, "udp", dns)
			}
			return nil, errors.New("connection refused")
		}})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { w.gw.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	eventually(t, "gateway online", w.gw.Online)
	return w
}

// slowLine forwards to addr like a 20 Mbit/s line with 15 ms of delay each way.
func (w *world) slowLine(t *testing.T, addr string) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	pump := func(dst, src net.Conn) {
		type chunk struct {
			data []byte
			at   time.Time
		}
		q := make(chan chunk, 64)
		go func() {
			defer close(q)
			next := time.Now()
			for {
				b := make([]byte, 4<<10)
				n, err := src.Read(b)
				if err != nil {
					return
				}
				if now := time.Now(); next.Before(now) {
					next = now
				}
				next = next.Add(time.Duration(n) * 8 * time.Second / 20e6)
				q <- chunk{b[:n], next.Add(15 * time.Millisecond)}
				time.Sleep(time.Until(next))
			}
		}()
		for c := range q {
			time.Sleep(time.Until(c.at))
			dst.Write(c.data)
		}
		dst.Close()
	}
	go func() {
		for {
			a, err := l.Accept()
			if err != nil {
				return
			}
			b, err := net.Dial("tcp", addr)
			if err != nil {
				a.Close()
				continue
			}
			w.lines.Store(a, true)
			go pump(a, b)
			go pump(b, a)
		}
	}()
	return l.Addr().String()
}

func fakeDNS(t *testing.T) string {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			var m dnsmessage.Message
			if m.Unpack(buf[:n]) != nil || len(m.Questions) == 0 {
				continue
			}
			m.Response = true
			m.Additionals = nil
			q := m.Questions[0]
			if q.Name.String() != "gestionale.cliente.local." {
				m.RCode = dnsmessage.RCodeNameError
			} else if q.Type == dnsmessage.TypeA {
				m.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: q.Name, Type: q.Type, Class: q.Class, TTL: 60},
					Body: &dnsmessage.AResource{A: [4]byte{192, 168, 1, 50}}}}
			}
			out, _ := m.Pack()
			pc.WriteTo(out, from)
		}
	}()
	return pc.LocalAddr().String()
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timeout: %s", what)
}

func (w *world) pair(t *testing.T, name string) State {
	t.Helper()
	priv := keys.NewPrivate()
	st, err := Pair(t.Context(), w.urls, priv, w.key.Public(), name, w.ask(t, priv, name))
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func (w *world) connect(t *testing.T, st State) (*Client, *http.Client) {
	t.Helper()
	c, err := New(t.Context(), w.urls, st, Events{Relay: func(bool, error) {}, PeerGone: func() {}, Log: func(string, ...any) {}})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "status", func() bool { _, _, err := c.Refresh(t.Context()); return err == nil })
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go c.ServeSOCKS(l)
	tr := &http.Transport{Proxy: http.ProxyURL(mustURL("socks5h://" + l.Addr().String())), DisableKeepAlives: true}
	return c, &http.Client{Transport: tr, Timeout: 20 * time.Second}
}

func get(h *http.Client, url string) ([]byte, error) {
	res, err := h.Get(url)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	return io.ReadAll(res.Body)
}

func TestCustomerAccess(t *testing.T) {
	w := newWorld(t)
	_, h := w.connect(t, w.pair(t, "Mac 1"))
	for _, url := range []string{"http://192.168.1.50/", "http://gestionale.cliente.local/", "http://gestionale/"} {
		b, err := get(h, url)
		if err != nil || !bytes.Equal(b, w.big) {
			t.Errorf("%s: %d bytes, %v", url, len(b), err)
		}
	}
	res, err := h.Post("http://192.168.1.50/", "", bytes.NewReader(w.big))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if b, err := io.ReadAll(res.Body); err != nil || !bytes.Equal(b, w.big) {
		t.Errorf("upload echo: %d bytes, %v", len(b), err)
	}
}

func TestRefusedDestinations(t *testing.T) {
	w := newWorld(t)
	c, h := w.connect(t, w.pair(t, "Mac"))
	// Ask the tunnel directly, as a modified client could.
	for _, a := range []string{"10.9.9.9:80", "192.168.1.15:80", "127.0.0.1:80"} {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		if conn, err := c.net.DialContext(ctx, "tcp", a); err == nil {
			conn.Close()
			t.Errorf("%s was reachable", a)
		}
		cancel()
		if _, hit := w.dialed.Load("tcp " + a); hit {
			t.Errorf("gateway dialed %s", a)
		}
	}
	w.vpnUp.Store(false)
	eventually(t, "VPN down", func() bool { return !w.gw.VPN().Connected })
	w.dialed.Clear()
	c.Refresh(t.Context())
	if _, err := get(h, "http://192.168.1.50/"); err == nil {
		t.Error("reachable with the VPN down")
	}
	if _, hit := w.dialed.Load("tcp 192.168.1.50:80"); hit {
		t.Error("dialed with the VPN down")
	}
}

func TestSeveralMacsAndRevoke(t *testing.T) {
	w := newWorld(t)
	s1, s2 := w.pair(t, "Mac 1"), w.pair(t, "Mac 2")
	if s1.TunnelIP == s2.TunnelIP {
		t.Fatal("same tunnel address")
	}
	_, h1 := w.connect(t, s1)
	_, h2 := w.connect(t, s2)
	var wg sync.WaitGroup
	for _, h := range []*http.Client{h1, h2} {
		wg.Go(func() {
			if b, err := get(h, "http://192.168.1.50/"); err != nil || !bytes.Equal(b, w.big) {
				t.Errorf("parallel: %d bytes, %v", len(b), err)
			}
		})
	}
	wg.Wait()
	if err := w.gw.Revoke(s1.PrivateKey.Public()); err != nil {
		t.Fatal(err)
	}
	h1.Timeout = 3 * time.Second
	if _, err := get(h1, "http://192.168.1.50/"); err == nil {
		t.Error("revoked Mac still works")
	}
	if _, err := get(h2, "http://192.168.1.50/"); err != nil {
		t.Errorf("other Mac: %v", err)
	}
}

func TestPairingCodes(t *testing.T) {
	w := newWorld(t)
	k1, k2, gw := keys.NewPrivate(), keys.NewPrivate(), w.key.Public()
	try := func(k keys.Key, code string) error {
		_, err := Pair(t.Context(), w.urls, k, gw, "x", code)
		return err
	}
	c1 := w.ask(t, k1, "one")
	if w.ask(t, k1, "one") != c1 {
		t.Error("asking again changed the code")
	}
	wrong := "2222-2222"
	if try(k1, wrong) == nil {
		t.Error("wrong code accepted")
	}
	if try(k2, c1) == nil {
		t.Error("code accepted from another Mac")
	}
	if err := try(k1, strings.ToLower(c1)); err != nil {
		t.Errorf("right code: %v", err)
	}
	if try(k1, c1) == nil {
		t.Error("code accepted twice")
	}
	c2 := w.ask(t, k2, "two")
	for range 5 {
		try(k2, wrong)
	}
	if try(k2, c2) == nil {
		t.Error("code still valid after five mistakes")
	}
	if n := len(w.gw.Peers()); n != 1 {
		t.Errorf("%d peers", n)
	}
}

func TestReconnect(t *testing.T) {
	w := newWorld(t)
	_, h := w.connect(t, w.pair(t, "Mac"))
	w.dropLines()
	eventually(t, "gateway notices", func() bool { return !w.gw.Online() })
	eventually(t, "working again", func() bool {
		b, err := get(h, "http://192.168.1.50/")
		return err == nil && bytes.Equal(b, w.big)
	})
}

func mustURL(s string) *url.URL {
	u, err := url.Parse(s)
	if err != nil {
		panic(err)
	}
	return u
}

// Names saved on the PC work on a Mac without touching its hosts file.
func TestSavedNames(t *testing.T) {
	w := newWorld(t)
	c, h := w.connect(t, w.pair(t, "Mac 1"))
	if err := w.gw.SaveHosts("", "Cliente", "192.168.1.50 portale.esempio.it intranet"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := AskNames(c.State().Names); !slices.Equal(n, []string{"portale.esempio.it", gateway.LocalSuffix}) {
		t.Error(n)
	}
	for _, url := range []string{"http://portale.esempio.it/", "http://intranet/", "http://gestionale.cliente.local/"} {
		if b, err := get(h, url); err != nil || !bytes.Equal(b, w.big) {
			t.Errorf("%s: %d bytes, %v", url, len(b), err)
		}
	}
}
