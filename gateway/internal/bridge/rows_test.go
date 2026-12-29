package bridge

import (
	"fmt"
	"net/netip"
	"testing"

	"bridgedeck/gateway/internal/gateway"
)

func TestVPNRows(t *testing.T) {
	on := []gateway.VPN{{Connected: true, ID: "openvpn/A", ClientID: "openvpn", Name: "A", Networks: []netip.Prefix{netip.MustParsePrefix("10.1.0.0/16")}},
		{ID: "openvpn/B", ClientID: "openvpn", Name: "B", FullTunnel: true}}
	on[0].SavedID, on[0].SavedName = "1", "Rossi"
	saved := []gateway.Saved{{ID: "1", Name: "Rossi", Client: "openvpn"}, {ID: "2", Name: "Bianchi", Client: "openvpn"}}
	rows := VPNRows(map[string]string{"forticlient": "x", "openvpn": "y"}, on, saved, "openvpn/A")
	got := ""
	for _, r := range rows {
		got += fmt.Sprintln(r.Name, "|", r.Detail, "|", r.InUse, r.CanOpen)
	}
	want := "FortiClient | Non connessa | false true\nRossi | OpenVPN, connessa, 1 rete | true true\nOpenVPN · B | Connessa, ma non dice quali reti ha | false true\nBianchi | OpenVPN, non connessa | false true\n"
	if got != want {
		t.Errorf("got\n%swant\n%s", got, want)
	}
}

func TestHostRows(t *testing.T) {
	v := gateway.VPN{Connected: true, Networks: []netip.Prefix{netip.MustParsePrefix("10.1.0.0/16")}}
	rows := HostRows([]gateway.HostList{{Name: "Spento", Text: "10.1.0.1 a"}, {Name: "Rossi", Text: "10.1.0.1 a\n10.2.0.1 b", On: true}, {Name: "Bianchi", Text: "10.1.0.9 a", On: true}}, v)
	got := ""
	for _, r := range rows {
		got += r.Name + ": " + r.Detail + "\n"
	}
	want := "Spento: 1 nome\nRossi: 2 nomi, 1 fuori dalle reti della VPN in uso\nBianchi: 1 nome, 1 già in Rossi, che vince\n"
	if got != want {
		t.Errorf("got\n%swant\n%s", got, want)
	}
}
