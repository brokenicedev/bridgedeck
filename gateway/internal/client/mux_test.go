//go:build !windows

package client

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"os"
	"syscall"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/tun/netstack"
)

// socketPair returns the two ends of a utun-like descriptor.
func socketPair(t *testing.T) (ours, theirs *os.File) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_DGRAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, fd := range fds {
		syscall.SetNonblock(fd, true)
		syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_SNDBUF, 1<<20)
		syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_RCVBUF, 1<<20)
	}
	return os.NewFile(uintptr(fds[0]), "utun"), os.NewFile(uintptr(fds[1]), "mac")
}

// fakeMac is a macOS network stack behind a utun-like descriptor.
func fakeMac(t *testing.T, st State) (*os.File, *netstack.Net) {
	ours, theirs := socketPair(t)
	dev, tnet, err := netstack.CreateNetTUN([]netip.Addr{st.TunnelIP}, []netip.Addr{st.GatewayIP}, 1280)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { theirs.Close(); dev.Close() })
	go func() {
		sizes := []int{0}
		for {
			b := make([]byte, 2048)
			b[3] = afInet
			if _, err := dev.Read([][]byte{b[4:]}, sizes, 0); err != nil {
				return
			}
			theirs.Write(b[:4+sizes[0]])
		}
	}()
	go func() {
		for {
			b := make([]byte, 2048)
			n, err := theirs.Read(b)
			if err != nil {
				return
			}
			dev.Write([][]byte{b[4:n]}, 0)
		}
	}()
	return ours, tnet
}

func TestEveryProgram(t *testing.T) {
	w := newWorld(t)
	st := w.pair(t, "mac")
	c, browser := w.connect(t, st)
	utun, mac := fakeMac(t, c.State())
	c.Attach(utun)
	program := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DisableKeepAlives: true,
		DialContext: func(ctx context.Context, n, a string) (net.Conn, error) { return mac.DialContext(ctx, n, a) }}}
	type result struct {
		n   int
		err error
	}
	results := make(chan result, 2)
	for _, h := range []*http.Client{program, browser} { // both at the same time
		go func() {
			b, err := get(h, "http://gestionale.cliente.local/")
			results <- result{len(b), err}
		}()
	}
	for range 2 {
		if r := <-results; r.err != nil || r.n != len(w.big) {
			t.Errorf("%d bytes, %v", r.n, r.err)
		}
	}
	// Other addresses must not reach the PC.
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, err := mac.DialContext(ctx, "tcp", "8.8.8.8:80"); err == nil {
		t.Error("an Internet address entered the tunnel")
	}
	if _, ok := w.dialed.Load("tcp 8.8.8.8:80"); ok {
		t.Error("the PC received an Internet address")
	}
	c.Attach(nil)
	if _, err := get(browser, "http://192.168.1.50/"); err != nil {
		t.Errorf("browser after closing the interface: %v", err)
	}
}

func TestPlanRoutes(t *testing.T) {
	pp, ip := netip.MustParsePrefix, netip.MustParseAddr
	pc, router := ip("192.168.1.15"), ip("192.168.1.1")
	keep := []netip.Addr{pc, router, ip("8.8.8.8")}
	for _, c := range []struct{ customer, local string }{
		{"192.168.1.0/24", "192.168.1.16/24"}, // same
		{"192.168.0.0/16", "192.168.1.16/24"}, // customer is larger
		{"192.168.1.0/24", "192.168.0.9/16"},  // local is larger
	} {
		n, lan := pp(c.customer), pp(c.local).Masked()
		r := PlanRoutes([]netip.Prefix{pp("10.0.0.0/24"), n}, "d.local", []netip.Prefix{pp(c.local), pp(c.local)}, keep)
		if r.Networks[0] != pp("10.0.0.0/24") || r.Domain != "d.local" {
			t.Errorf("%v", r)
		}
		for a := n.Addr(); n.Contains(a); a = a.Next() {
			best := -1
			for _, p := range r.Networks {
				if p == lan {
					t.Fatalf("%v: %v already belongs to the system", c, p)
				}
				if p.Contains(a) {
					best = max(best, p.Bits())
				}
			}
			tunnel := best >= 0 && !(lan.Contains(a) && lan.Bits() > best)
			if tunnel == (a == pc || a == router) {
				t.Fatalf("%v: %v in the tunnel: %v", c, a, tunnel)
			}
		}
	}
}

// An office VPN can already have the customer's network, whole and in halves.
func TestPlanRoutesOverVPN(t *testing.T) {
	pp := netip.MustParsePrefix
	n, pc := pp("192.168.60.0/24"), netip.MustParseAddr("192.168.1.15")
	vpn := []netip.Prefix{pp("0.0.0.0/1"), pp("128.0.0.0/1"), pp("192.168.1.0/24"), n, pp("192.168.60.0/25"), pp("192.168.60.128/25")}
	r := PlanRoutes([]netip.Prefix{n}, "", vpn, []netip.Addr{pc})
	for a := n.Addr(); n.Contains(a); a = a.Next() {
		ours, theirs := -1, -1
		for _, p := range r.Networks {
			if p.Contains(a) {
				ours = max(ours, p.Bits())
			}
		}
		for _, p := range vpn {
			if p.Contains(a) {
				theirs = max(theirs, p.Bits())
			}
		}
		if ours <= theirs {
			t.Fatalf("%v goes to the VPN: %v", a, r.Networks)
		}
	}
}
