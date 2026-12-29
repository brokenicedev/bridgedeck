package gateway

import "strings"

// Client is a VPN program that may be installed on this PC.
type Client struct {
	ID, Name string
	// Personal clients connect to the person's own networks: never used unless chosen.
	Personal  bool
	adapters  []string // in the network adapter's description or name, lowercase
	shortcuts []string // start of the Start menu entry, lowercase, best first
}

// WindowsVPN is the client built into Windows.
const WindowsVPN = "windows"

// OtherVPN is a VPN of an unknown program.
const OtherVPN = "custom"

// Clients lists the known programs. The first that matches wins, so generic
// adapters (TAP, Wintun), which several programs share, come after the others.
var Clients = []Client{
	{ID: "forticlient", Name: "FortiClient", adapters: []string{"fortinet", "forticlient"}, shortcuts: []string{"forticlient"}},
	{ID: "cisco", Name: "Cisco Secure Client", adapters: []string{"cisco anyconnect", "cisco secure client", "cisco systems vpn"}, shortcuts: []string{"cisco secure client", "cisco anyconnect"}},
	{ID: "globalprotect", Name: "GlobalProtect", adapters: []string{"pangp"}, shortcuts: []string{"globalprotect"}},
	{ID: "checkpoint", Name: "Check Point", adapters: []string{"check point"}, shortcuts: []string{"check point"}},
	{ID: "sonicwall", Name: "SonicWall", adapters: []string{"sonicwall"}, shortcuts: []string{"sonicwall", "netextender", "global vpn client"}},
	{ID: "ivanti", Name: "Ivanti Secure Access", adapters: []string{"juniper networks", "pulse secure", "ivanti"}, shortcuts: []string{"ivanti secure access", "pulse secure"}},
	{ID: "f5", Name: "BIG-IP Edge Client", adapters: []string{"f5 networks", "f5 vpn"}, shortcuts: []string{"big-ip edge"}},
	{ID: "sophos", Name: "Sophos Connect", adapters: []string{"sophos"}, shortcuts: []string{"sophos connect"}},
	{ID: "tailscale", Name: "Tailscale", Personal: true, adapters: []string{"tailscale"}, shortcuts: []string{"tailscale"}},
	{ID: "zerotier", Name: "ZeroTier", Personal: true, adapters: []string{"zerotier"}, shortcuts: []string{"zerotier"}},
	{ID: "openvpn", Name: "OpenVPN", adapters: []string{"openvpn", "tap-windows", "wintun userspace"}, shortcuts: []string{"openvpn gui", "openvpn connect"}},
	{ID: "wireguard", Name: "WireGuard", adapters: []string{"wireguard"}, shortcuts: []string{"wireguard"}},
	{ID: WindowsVPN, Name: "VPN di Windows"},
}

// clientOf recognizes a network adapter. dialUp marks the connections made by Windows itself.
func clientOf(description, name string, dialUp bool) (Client, bool) {
	text := strings.ToLower(description + "\n" + name)
	for _, c := range Clients {
		for _, a := range c.adapters {
			if strings.Contains(text, a) {
				return c, true
			}
		}
	}
	return Clients[len(Clients)-1], dialUp
}

// ClientOfShortcut recognizes a Start menu entry. The lowest rank is the best one.
func ClientOfShortcut(name string) (id string, rank int, ok bool) {
	name = strings.ToLower(name)
	for _, no := range []string{"uninstall", "disinstalla", "manual", "help", "guida", "readme", "notes", "diagnostic", "website", "http"} {
		if strings.Contains(name, no) {
			return "", 0, false
		}
	}
	for _, c := range Clients {
		for i, s := range c.shortcuts {
			if strings.HasPrefix(name, s) {
				return c.ID, i*1000 + len(name), true
			}
		}
	}
	return "", 0, false
}
