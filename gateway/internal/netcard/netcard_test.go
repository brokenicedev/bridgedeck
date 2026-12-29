//go:build darwin

package netcard

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"bridgedeck/gateway/internal/client"

	"golang.org/x/sys/unix"
)

var (
	ip = netip.MustParseAddr("198.18.77.2")
	gw = netip.MustParseAddr("198.18.77.1")
)

func wanted(domain string, nets ...string) client.Routes {
	r := client.Routes{Domain: domain}
	for _, n := range nets {
		r.Networks = append(r.Networks, netip.MustParsePrefix(n))
	}
	return r
}

func TestApplyAndUndo(t *testing.T) {
	var log []string
	table := map[string]bool{"192.168.1.0/24 en7": true}
	s := &system{utun: "utun9", run: func(in string, a ...string) (string, error) {
		log = append(log, strings.Join(a, " ")+in)
		if a[0] == "/sbin/route" {
			k := a[4] + " " + a[6]
			if a[2] == "add" && table[k] {
				return "route: writing to routing socket: File exists", nil
			}
			table[k] = a[2] == "add"
		}
		return "", nil
	}}
	r := wanted("d.local", "10.0.0.0/24", "192.168.1.0/25")
	for range 2 {
		if err := s.apply(request{ip, gw, r}); err != nil {
			t.Fatal(err)
		}
	}
	all := strings.Join(log, "\n")
	if strings.Contains(all, " en7") {
		t.Error("a local route was touched")
	}
	if strings.Count(all, "SupplementalMatchDomains * d.local") != 1 {
		t.Error(all)
	}
	s.undo()
	for k, on := range table {
		if on != (k == "192.168.1.0/24 en7") {
			t.Errorf("after undo %s: %v", k, on)
		}
	}
}

func TestHostileRequests(t *testing.T) {
	for _, r := range []client.Routes{wanted("", "0.0.0.0/0"), wanted("", "0.0.0.0/1"), wanted("", "127.0.0.0/8"), wanted("", "224.0.0.0/8"),
		wanted("x\nset State:/evil", "10.0.0.0/24")} {
		if (request{ip, gw, r}).check() == nil {
			t.Errorf("accepted %+v", r)
		}
	}
	if (request{netip.MustParseAddr("192.168.1.1"), gw, client.Routes{}}).check() == nil {
		t.Error("tunnel address accepted")
	}
}

func TestDescriptorAndCleanup(t *testing.T) {
	r, w, _ := os.Pipe()
	undone := make(chan bool, 1)
	card, err := open(t.Context(), ip, gw, func(_ context.Context, path string) error {
		conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
		if err != nil {
			return err
		}
		defer conn.Close()
		hello, _ := json.Marshal(reply{Interface: "utun9"})
		conn.WriteMsgUnix(append(hello, '\n'), unix.UnixRights(int(r.Fd())), nil)
		s := &system{utun: "utun9", run: func(string, ...string) (string, error) { return "", nil }}
		serve(conn, s)
		s.undo()
		undone <- len(s.networks) == 0
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	w.WriteString("hi")
	b := make([]byte, 2)
	if card.File.Read(b); string(b) != "hi" || card.Name != "utun9" {
		t.Errorf("%q %q", b, card.Name)
	}
	for range 2 {
		if gone, err := card.Set(wanted("d.local", "10.0.0.0/24")); gone || err != nil {
			t.Error(gone, err)
		}
	}
	card.Close()
	select {
	case ok := <-undone:
		if !ok {
			t.Error("routes left")
		}
	case <-time.After(3 * time.Second):
		t.Error("helper still running")
	}
	if _, err := open(t.Context(), ip, gw, func(context.Context, string) error { return ErrDenied }); err != ErrDenied {
		t.Error(err)
	}
}

func TestThisMac(t *testing.T) {
	t.Log(OtherRoutes("utun9"), Infrastructure())
}

func TestNames(t *testing.T) {
	var got string
	s := &system{utun: "utun9", run: func(in string, _ ...string) (string, error) { got += in; return "", nil }}
	r := request{IP: netip.MustParseAddr("198.18.77.2"), Gateway: netip.MustParseAddr("198.18.77.1"),
		Routes: client.Routes{Domain: "d.local", Names: []string{"a.example.it", "bridgedeck.internal"}}}
	if err := s.apply(r); err != nil || !strings.Contains(got, "SupplementalMatchDomains * d.local a.example.it bridgedeck.internal\n") {
		t.Error(err, got)
	}
	for _, bad := range []string{"com", "a.b\nset x", "a.b c", ""} {
		if r.Names = []string{bad}; r.check() == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// Without an answer from the app's helper the engine goes on, to ask for the password.
func TestHelperSilent(t *testing.T) {
	asked := ""
	if card, err := viaApp(t.Context(), func(s string) { asked = s }, 100*time.Millisecond, ip, gw); err == nil || card != nil {
		t.Error("no error")
	}
	if ok, _ := regexp.MatchString(`^/tmp/bridgedeck[0-9]+/s$`, asked); !ok {
		t.Errorf("%q: Helper/main.swift would refuse it", asked)
	}
}
