package gateway

import (
	"fmt"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/net/dns/dnsmessage"

	"bridgedeck/gateway/internal/keys"
	"bridgedeck/gateway/internal/state"
)

func TestParseHosts(t *testing.T) {
	h, err := ParseHosts("# server\r\n10.0.0.5\tGestionale.Cliente.it intranet # note\r\n\r\n10.0.0.6 intranet\r\n")
	if err != nil || len(h) != 2 || h[0].Name != "gestionale.cliente.it" || h[1].IP != netip.MustParseAddr("10.0.0.5") {
		t.Error(h, err)
	}
	for _, bad := range []string{"intranet 10.0.0.5", "10.0.0.5", "127.0.0.1 x", "10.0.0.5 a b!", "10.0.0.5 localhost", "::1 x", "10.0.0.5 a..b", strings.Repeat("10.0.0.5 a\n", 3) + "x"} {
		if h, err := ParseHosts(bad); err == nil {
			t.Errorf("%q accepted: %v", bad, h)
		}
	}
	got := ImportHosts("\ufeff# Copyright Microsoft\r\n127.0.0.1 localhost\r\n::1 localhost\r\n0.0.0.0 ads.example\r\n10.0.0.5 gestionale\r\n")
	if got != "10.0.0.5 gestionale" {
		t.Errorf("%q", got)
	}
}

func prefixes(list ...string) (out []netip.Prefix) {
	for _, p := range list {
		out = append(out, netip.MustParsePrefix(p))
	}
	return
}

func ask(t *testing.T, g *Gateway, name string, kind dnsmessage.Type) (dnsmessage.RCode, string) {
	t.Helper()
	q := dnsmessage.Message{Header: dnsmessage.Header{ID: 7, RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName(name), Type: kind, Class: dnsmessage.ClassINET}}}
	b, _ := q.Pack()
	var m dnsmessage.Message
	if err := m.Unpack(g.answer(b, netip.Addr{})); err != nil || m.ID != 7 || !m.Response {
		t.Fatal(name, err)
	}
	if len(m.Answers) == 0 {
		return m.RCode, ""
	}
	return m.RCode, netip.AddrFrom4(m.Answers[0].Body.(*dnsmessage.AResource).A).String()
}

func TestSavedVPNs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.json")
	scan := Scan{}
	g, err := New(Options{Path: path, State: State{PrivateKey: keys.NewPrivate()}, Log: t.Logf,
		Detector: func() (Scan, error) { return Scan{VPNs: append([]VPN(nil), scan.VPNs...)}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	// Two customers in the same program, on the same adapter.
	rossi := VPN{ID: "openvpn/x", ClientID: "openvpn", Client: "OpenVPN", Connected: true, Networks: prefixes("10.8.0.0/24", "192.168.10.0/24")}
	bianchi := VPN{ID: "openvpn/x", ClientID: "openvpn", Client: "OpenVPN", Connected: true, Networks: prefixes("10.9.0.0/24", "192.168.20.0/24", "192.168.21.0/24")}
	use := func(want string, list ...VPN) {
		t.Helper()
		scan.VPNs = list
		g.refreshVPN(false)
		if got := g.VPN().SavedName; got != want {
			t.Fatalf("recognized %q, want %q", got, want)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	use("", rossi)
	must(g.SaveVPN("openvpn/x", "", " Rossi "))
	use("Rossi", rossi)
	use("", bianchi)
	must(g.SaveVPN("openvpn/x", "", "Bianchi"))
	if g.SaveVPN("openvpn/x", g.Saved()[1].ID, "rossi") == nil {
		t.Error("same name twice")
	}

	// The names follow their switches, not the VPN.
	must(g.SaveHosts("", "Rossi", "192.168.10.5 gestionale.rossi.it intranet"))
	must(g.SaveHosts("", "Bianchi", "192.168.20.7 intranet"))
	first, second := g.HostLists()[0].ID, g.HostLists()[1].ID
	check := func(name string, kind dnsmessage.Type, code dnsmessage.RCode, ip string) {
		t.Helper()
		if c, got := ask(t, g, name, kind); c != code || got != ip {
			t.Errorf("%s: %v %q, want %v %q", name, c, got, code, ip)
		}
	}
	for _, on := range [][]VPN{{rossi}, {bianchi}, nil} {
		scan.VPNs = on
		g.refreshVPN(false)
		check("gestionale.rossi.it.", dnsmessage.TypeA, dnsmessage.RCodeSuccess, "192.168.10.5")
		check("Intranet.bridgedeck.internal.", dnsmessage.TypeA, dnsmessage.RCodeSuccess, "192.168.10.5")
		check("intranet.", dnsmessage.TypeAAAA, dnsmessage.RCodeSuccess, "")
	}
	use("Rossi", rossi)
	must(g.UseHosts(first, false))
	check("intranet.bridgedeck.internal.", dnsmessage.TypeA, dnsmessage.RCodeSuccess, "192.168.20.7")
	must(g.SaveHosts(first, "Rossi Spa", "192.168.10.5 gestionale.rossi.it intranet"))
	if g.HostLists()[0].On {
		t.Error("an edit turned the list on")
	}
	must(g.UseHosts(second, false))
	check("intranet.bridgedeck.internal.", dnsmessage.TypeA, dnsmessage.RCodeNameError, "")
	must(g.UseHosts(first, true))
	must(g.DeleteHosts(second))
	many := ""
	for i := range MaxHosts {
		many += fmt.Sprintf("10.0.0.1 host%d\n", i)
	}
	if g.SaveHosts("", "Troppi", many) == nil || g.SaveHosts("", "Vuoto", "# niente") == nil {
		t.Error("bad list accepted")
	}

	// Everything is there after a restart.
	var st State
	must(state.Load(path, &st))
	again, err := New(Options{Path: path, State: st, Log: t.Logf, Detector: func() (Scan, error) { return scan, nil }})
	must(err)
	if h := again.Hosts(); len(h) != 2 || len(again.Saved()) != 2 || len(again.HostLists()) != 1 {
		t.Error(h, again.Saved(), again.HostLists())
	}
	must(g.DeleteVPN(g.Saved()[0].ID))
	use("", rossi)
}
