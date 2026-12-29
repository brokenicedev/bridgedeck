package gateway

import (
	"net/netip"
	"slices"
)

// VPN is a connection of this PC to a customer.
type VPN struct {
	Connected  bool           `json:"connected"`
	Client     string         `json:"client,omitempty"` // name of the program
	Networks   []netip.Prefix `json:"networks"`
	DNS        []netip.Addr   `json:"-"`
	Domain     string         `json:"domain,omitempty"`
	FullTunnel bool           `json:"full_tunnel,omitempty"`

	ID                 string     `json:"-"` // the same at every connection
	ClientID           string     `json:"-"`
	Name               string     `json:"-"` // of the network adapter
	Personal           bool       `json:"-"`
	SavedID, SavedName string     `json:"-"`
	LocalIP            netip.Addr `json:"-"` // source address for connections to the customer

	HostIPs []netip.Addr `json:"-"` // this PC's own addresses, never reachable by Macs
}

// Allows reports whether a Mac may reach ip. Networks come from the live VPN
// routes, so nothing is reachable while the VPN is down. Without this check
// 192.168.1.50 would then reach the office network instead of the customer's.
func (v VPN) Allows(ip netip.Addr) bool {
	return v.Connected && !slices.Contains(v.HostIPs, ip) &&
		slices.ContainsFunc(v.Networks, func(p netip.Prefix) bool { return p.Contains(ip) })
}

// addRoute adds a route of the VPN's adapter.
func (v *VPN) addRoute(p netip.Prefix) {
	ip := p.Addr()
	switch {
	case p.Bits() <= 1: // the Internet, whole or in two halves as OpenVPN does
		v.FullTunnel = true
	case ip == v.LocalIP, ip.IsMulticast(), ip.IsLoopback(), ip == netip.AddrFrom4([4]byte{255, 255, 255, 255}):
	default:
		v.Networks = append(v.Networks, p)
	}
}

// finish drops the addresses that Windows lists on their own though a network has them.
func (v *VPN) finish() {
	all := v.Networks
	v.Networks = nil
	for _, p := range all {
		if p.Bits() < 32 || !slices.ContainsFunc(all, func(n netip.Prefix) bool { return n.Bits() < 32 && n.Contains(p.Addr()) }) {
			v.Networks = append(v.Networks, p)
		}
	}
	v.Connected = len(v.Networks) > 0 || v.FullTunnel
}

// Scan is what a Detector sees at one moment.
type Scan struct {
	VPNs    []VPN // connected ones only
	HostIPs []netip.Addr
}

// Detector reads the current VPNs.
type Detector func() (Scan, error)

// Static returns a fixed VPN, for tests without a real one.
func Static(networks []netip.Prefix, dns []netip.Addr, domain string) Detector {
	return func() (Scan, error) {
		return Scan{VPNs: []VPN{{ID: "static", Client: "VPN", Connected: true, Networks: networks, DNS: dns, Domain: domain}}}, nil
	}
}

// chooser decides which VPN the Macs use: one at a time, so that customers never mix.
type chooser struct {
	current   string
	preferred string          // last choice of the person
	passed    map[string]bool // on while another was in use
}

// pick returns the VPN to use among the connected ones, or nil.
func (c *chooser) pick(vpns []VPN) *VPN {
	find := func(id string) *VPN {
		for i := range vpns {
			if id != "" && vpns[i].ID == id {
				return &vpns[i]
			}
		}
		return nil
	}
	for id := range c.passed {
		if find(id) == nil {
			delete(c.passed, id)
		}
	}
	v := find(c.current)
	if v == nil {
		var free []*VPN
		for i := range vpns {
			// If the one in use drops, moving by itself to another customer's
			// would send the Macs to the wrong servers.
			if !vpns[i].Personal && !c.passed[vpns[i].ID] {
				free = append(free, &vpns[i])
			}
		}
		if p := find(c.preferred); p != nil && !c.passed[p.ID] {
			v = p
		} else if len(free) == 1 {
			v = free[0]
		}
	}
	if v == nil {
		c.current = ""
		return nil
	}
	c.use(v.ID, vpns)
	return v
}

func (c *chooser) use(id string, vpns []VPN) {
	c.current, c.passed = id, map[string]bool{}
	for _, v := range vpns {
		if v.ID != id {
			c.passed[v.ID] = true
		}
	}
}
