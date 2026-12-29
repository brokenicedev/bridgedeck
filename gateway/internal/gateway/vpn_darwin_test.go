package gateway

import (
	"net/netip"
	"testing"
)

func TestMacVPN(t *testing.T) {
	list := parseDNS(`DNS configuration

resolver #1
  search domain[0] : home.example
  nameserver[0] : 192.168.1.1
  if_index : 27 (en7)

resolver #2
  domain   : local
  options  : mdns

resolver #3
  domain   : cliente.local
  nameserver[0] : 10.8.0.1
  nameserver[1] : 172.20.0.5
  if_index : 30 (utun9)

resolver #4
  domain   : bridgedeck.example
  nameserver[0] : 198.18.77.1
  if_index : 31 (utun9)
`)
	v := VPN{Name: "utun9", LocalIP: netip.MustParseAddr("10.8.0.6"), Networks: prefixes("10.8.0.0/24")}
	v.useDNS(list)
	if len(v.DNS) != 2 || v.Domain != "cliente.local" {
		t.Errorf("%v %q", v.DNS, v.Domain)
	}
	for _, c := range []struct{ service, local, id, client string }{
		{"FortiClient VPN", "10.8.0.6", "forticlient/FortiClient VPN", "FortiClient"},
		{"OpenVPN", "10.8.0.6", "openvpn/OpenVPN", "OpenVPN"},
		{"", "100.90.1.2", "tailscale/Tailscale", "Tailscale"},
		{"Ufficio", "10.8.0.6", "custom/Ufficio", "VPN"},
		{"", "10.8.0.6", "custom/10.8.0.0/24", "VPN"},
	} {
		v := VPN{ClientID: OtherVPN, Name: "utun9", LocalIP: netip.MustParseAddr(c.local), Networks: prefixes("10.8.0.0/24")}
		if v.identify(c.service); v.ID != c.id || v.Client != c.client || v.Personal != (c.client == "Tailscale") {
			t.Errorf("%q: %+v", c.service, v)
		}
	}
	// On this Mac: whatever is connected, never BridgeDeck's own interface.
	s, err := Detect("")()
	if err != nil || len(s.HostIPs) == 0 {
		t.Fatal(s, err)
	}
	for _, v := range s.VPNs {
		if ownNet.Contains(v.LocalIP) {
			t.Error("found itself")
		}
		t.Logf("%s (%s): %d networks, %d DNS", v.Client, v.Name, len(v.Networks), len(v.DNS))
	}
}
