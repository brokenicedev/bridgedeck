package client

import (
	"net/netip"
	"slices"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// The computer with the VPN says which networks and names it has. This Mac does not
// take its word for everything: if that computer were compromised, it could ask
// for the traffic to the whole Internet.

var (
	private = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.168.0.0/16"), netip.MustParsePrefix("100.64.0.0/10")}
	// Never a customer's: this Mac, link-local, BridgeDeck's own tunnel, multicast.
	unusable = []netip.Prefix{netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("127.0.0.0/8"),
		netip.MustParsePrefix("169.254.0.0/16"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("224.0.0.0/3")}
)

func within(n netip.Prefix, list []netip.Prefix) bool {
	return slices.ContainsFunc(list, func(p netip.Prefix) bool { return p.Bits() <= n.Bits() && p.Contains(n.Addr()) })
}

// sift divides the networks offered by the PC: those to use, and the public ones
// that wait for the person's consent. What can never be right is left out.
func sift(offered, approved []netip.Prefix) (use, ask []netip.Prefix) {
	for _, n := range offered {
		if !n.IsValid() || !n.Addr().Is4() || n.Bits() < 8 {
			continue
		}
		n = n.Masked()
		switch {
		case slices.ContainsFunc(unusable, n.Overlaps):
		case within(n, private) || within(n, approved):
			use = append(use, n)
		default:
			ask = append(ask, n)
		}
	}
	return
}

// ownName reports whether a domain can belong to one customer: "cliente.it" can,
// "it" or "co.uk" would bring here the names of everybody. ".local" alone is
// for the devices around this Mac.
func ownName(name string) bool {
	name = strings.ToLower(strings.Trim(name, "."))
	if name == "" || name == "local" {
		return false
	}
	suffix, official := publicsuffix.PublicSuffix(name)
	return suffix != name || !official && !strings.Contains(name, ".")
}

func ownNames(names []string) (out []string) {
	for _, n := range names {
		// Names without dots are asked with BridgeDeck's own suffix.
		if !strings.Contains(n, ".") || ownName(n) {
			out = append(out, n)
		}
	}
	return
}
