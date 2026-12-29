package gateway

import (
	"net"
	"net/netip"
	"path/filepath"
	"testing"

	"bridgedeck/gateway/internal/keys"
)

func TestClientOf(t *testing.T) {
	for _, c := range []struct {
		description, name string
		dialUp            bool
		want              string
	}{
		{"Fortinet SSL VPN Virtual Ethernet Adapter", "Ethernet 3", false, "forticlient"},
		{"Fortinet Virtual Ethernet Adapter (NDIS 6.30)", "Ethernet 2", false, "forticlient"},
		{"TAP-Windows Adapter V9", "OpenVPN TAP-Windows6", false, "openvpn"},
		{"TAP-Windows Adapter V9 for OpenVPN Connect", "Local Area Connection", false, "openvpn"},
		{"OpenVPN Data Channel Offload", "OpenVPN Data Channel Offload", false, "openvpn"},
		{"Wintun Userspace Tunnel", "OpenVPN Wintun", false, "openvpn"},
		{"Tailscale Tunnel", "Tailscale", false, "tailscale"},
		{"WireGuard Tunnel", "cliente", false, "wireguard"},
		{"Cliente X", "Cliente X", true, "windows"},
		{"Intel(R) Ethernet Connection", "Ethernet", false, ""},
		{"Hyper-V Virtual Ethernet Adapter", "vEthernet", false, ""},
	} {
		got, ok := clientOf(c.description, c.name, c.dialUp)
		if ok != (c.want != "") || ok && got.ID != c.want {
			t.Errorf("%s: %q %v", c.description, got.ID, ok)
		}
	}
	for name, want := range map[string]string{"FortiClient": "forticlient", "OpenVPN GUI": "openvpn", "OpenVPN Connect": "openvpn",
		"Uninstall OpenVPN": "", "OpenVPN Manual Page": "", "Excel": ""} {
		if id, _, _ := ClientOfShortcut(name); id != want {
			t.Errorf("%s: %q", name, id)
		}
	}
}

func TestRoutes(t *testing.T) {
	v := VPN{LocalIP: netip.MustParseAddr("10.8.0.6")}
	for _, p := range []string{"0.0.0.0/1", "128.0.0.0/1", "10.8.0.0/24", "10.8.0.6/32", "10.8.0.255/32", "224.0.0.0/4", "255.255.255.255/32", "172.20.1.5/32"} {
		v.addRoute(netip.MustParsePrefix(p))
	}
	v.finish()
	if !v.FullTunnel || !v.Connected || len(v.Networks) != 2 || v.Allows(netip.MustParseAddr("8.8.8.8")) || !v.Allows(netip.MustParseAddr("172.20.1.5")) {
		t.Errorf("%+v", v)
	}
}

func TestPick(t *testing.T) {
	a, b, home := VPN{ID: "a"}, VPN{ID: "b"}, VPN{ID: "home", Personal: true}
	c := chooser{}
	step := func(what, want string, on ...VPN) {
		t.Helper()
		got := ""
		if v := c.pick(on); v != nil {
			got = v.ID
		}
		if got != want {
			t.Fatalf("%s: %q, want %q", what, got, want)
		}
	}
	step("none", "")
	step("personal only", "", home)
	step("turned on after BridgeDeck", "a", a, home)
	step("second one turned on", "a", b, a)
	step("the one in use drops: never another customer by itself", "", b)
	step("it comes back", "a", a, b)
	step("all off", "")
	step("the other one alone", "b", b)
	step("off", "")
	step("two together", "", a, b)
	c.preferred = "b"
	step("two together, with a last choice", "b", a, b)
	c.use("home", []VPN{a, b, home})
	step("personal, chosen", "home", a, b, home)
}

func TestSwitchVPN(t *testing.T) {
	ip, net10 := netip.MustParseAddr, []netip.Prefix{netip.MustParsePrefix("10.0.0.0/24")}
	scan := Scan{}
	g, err := New(Options{Path: filepath.Join(t.TempDir(), "s.json"), State: State{PrivateKey: keys.NewPrivate()},
		Detector: func() (Scan, error) { return scan, nil }, Log: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	g.refreshVPN(true)
	if g.VPN().Connected {
		t.Fatal("connected to nothing")
	}
	a := VPN{ID: "a", Client: "A", Connected: true, Networks: net10, LocalIP: ip("127.0.0.1")}
	b := VPN{ID: "b", Client: "B", Connected: true, Networks: net10, LocalIP: ip("127.0.0.2")}
	scan.VPNs = []VPN{a}
	g.refreshVPN(false) // no restart
	if g.VPN().ID != "a" {
		t.Fatal("not picked up")
	}
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	defer l.Close()
	conn, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer g.track(conn)()
	scan.VPNs = []VPN{a, b}
	g.refreshVPN(false)
	if _, err := conn.Write([]byte("x")); err != nil || g.VPN().ID != "a" {
		t.Fatal("changed by itself", err)
	}
	if len(g.CustomerIPs()) != 2 {
		t.Error(g.CustomerIPs())
	}
	if err := g.UseVPN("b"); err != nil || g.VPN().ID != "b" {
		t.Fatal(err, g.VPN().ID)
	}
	if _, err := conn.Write([]byte("x")); err == nil {
		t.Error("a connection to the previous customer is still open")
	}
	if g.UseVPN("gone") == nil {
		t.Error("used a VPN that is not connected")
	}
}
