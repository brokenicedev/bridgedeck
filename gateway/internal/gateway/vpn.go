package gateway

import (
	"net/netip"
	"slices"
)

// VPN is what the gateway knows about the FortiClient connection.
type VPN struct {
	Connected  bool           `json:"connected"`
	Adapter    string         `json:"adapter,omitempty"`
	Networks   []netip.Prefix `json:"networks"`
	DNS        []netip.Addr   `json:"-"`
	Domain     string         `json:"domain,omitempty"`
	FullTunnel bool           `json:"full_tunnel,omitempty"`

	LocalIP netip.Addr   `json:"-"` // source address for connections to the customer
	HostIPs []netip.Addr `json:"-"` // this PC's own addresses, never reachable by Macs
}

// Allows reports whether a Mac may reach ip. Networks come from the live VPN
// routes, so nothing is reachable while the VPN is down. Without this check
// 192.168.1.50 would then reach the office network instead of the customer's.
func (v VPN) Allows(ip netip.Addr) bool {
	return v.Connected && !slices.Contains(v.HostIPs, ip) &&
		slices.ContainsFunc(v.Networks, func(p netip.Prefix) bool { return p.Contains(ip) })
}

// Detector reads the current VPN state.
type Detector func() (VPN, error)

// Static returns a fixed VPN, for tests without FortiClient.
func Static(networks []netip.Prefix, dns []netip.Addr, domain string) Detector {
	return func() (VPN, error) {
		return VPN{Connected: true, Adapter: "static", Networks: networks, DNS: dns, Domain: domain}, nil
	}
}
