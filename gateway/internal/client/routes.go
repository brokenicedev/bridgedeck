package client

import (
	"net/netip"
	"slices"
	"strings"

	"bridgedeck/gateway/internal/gateway"
)

// Routes is what the system needs to send the customer networks into the tunnel.
type Routes struct {
	Networks []netip.Prefix `json:"networks"`
	Domain   string         `json:"domain"`
	Names    []string       `json:"names,omitempty"` // other names to ask to the customer's DNS
}

// AskNames lists what the system must ask to the PC to find the host names saved there.
func AskNames(names []string) (out []string) {
	short := false
	for _, n := range names {
		if strings.Contains(n, ".") {
			out = append(out, n)
		} else {
			short = true
		}
	}
	if short { // the system completes names without dots
		out = append(out, gateway.LocalSuffix)
	}
	return
}

// PlanRoutes gives the customer networks precedence over the local ones. keep
// lists what must stay local even so: the PC, the router and the DNS servers.
// They are left out of the routes, so the system reaches them exactly as before.
func PlanRoutes(networks []netip.Prefix, domain string, local []netip.Prefix, keep []netip.Addr) Routes {
	taken := func(p netip.Prefix) bool { // by another route, whose own halves are added below
		return p.Bits() <= 30 && slices.ContainsFunc(local, func(l netip.Prefix) bool { return l.Masked() == p })
	}
	r := Routes{Networks: []netip.Prefix{}, Domain: domain}
	var add func(p netip.Prefix)
	add = func(p netip.Prefix) {
		if slices.ContainsFunc(keep, p.Contains) {
			if p.Bits() < 32 {
				a, b := halves(p)
				add(a)
				add(b)
			}
			return
		}
		if !taken(p) && !slices.Contains(r.Networks, p) {
			r.Networks = append(r.Networks, p)
		}
	}
	for _, n := range networks {
		n = n.Masked()
		if !n.Addr().Is4() {
			continue
		}
		same := false
		for _, l := range local {
			lan := l.Masked()
			if !lan.Addr().Is4() || lan.Bits() < n.Bits() || lan.Bits() > 30 || !n.Contains(lan.Addr()) {
				continue
			}
			// The system already has a route for lan: two halves are more specific and win.
			same = same || lan == n
			a, b := halves(lan)
			add(a)
			add(b)
		}
		if !same {
			add(n)
		}
	}
	return r
}

func halves(p netip.Prefix) (netip.Prefix, netip.Prefix) {
	b := p.Addr().As4()
	bit := p.Bits()
	b[bit/8] |= 0x80 >> (bit % 8)
	return netip.PrefixFrom(p.Addr(), bit+1), netip.PrefixFrom(netip.AddrFrom4(b), bit+1)
}
