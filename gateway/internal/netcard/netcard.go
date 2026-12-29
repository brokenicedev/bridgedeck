// Package netcard gives the Mac a network interface for the customer networks.
//
// Only a small helper runs as administrator: it creates the interface, hands it
// to the engine over a private socket and manages routes and DNS. When the engine
// ends, for any reason, the socket closes and the helper undoes everything.
package netcard

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strings"

	"bridgedeck/gateway/internal/client"
	"bridgedeck/gateway/internal/gateway"
)

// Command is the hidden bridgeclient command that runs the helper.
const Command = "_scheda"

// ErrDenied means that the administrator password was not given.
var ErrDenied = errors.New("administrator permission denied")

// request is the complete configuration wanted by the engine.
type request struct {
	IP      netip.Addr `json:"ip"`
	Gateway netip.Addr `json:"gateway"`
	client.Routes
}

type reply struct {
	Interface string `json:"interface,omitempty"` // first message, with the descriptor
	Error     string `json:"error,omitempty"`
}

var (
	domainRE  = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]{0,250}[A-Za-z0-9])?$`)
	tunnelNet = netip.MustParsePrefix("198.18.0.0/15")
	reserved  = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("169.254.0.0/16"),
		netip.MustParsePrefix("224.0.0.0/3"), netip.MustParsePrefix("0.0.0.0/8")}
)

// check protects the system from wrong or hostile requests: the helper is root.
func (r request) check() error {
	if !tunnelNet.Contains(r.IP) || !tunnelNet.Contains(r.Gateway) || r.IP == r.Gateway {
		return errors.New("invalid tunnel address")
	}
	if len(r.Networks) > 1000 {
		return errors.New("too many routes")
	}
	for _, n := range r.Networks {
		if !n.IsValid() || !n.Addr().Is4() || n.Bits() < 8 || n != n.Masked() {
			return fmt.Errorf("invalid network %v", n)
		}
		for _, x := range reserved {
			if x.Overlaps(n) {
				return fmt.Errorf("reserved network %v", n)
			}
		}
	}
	if r.Domain != "" && !domainRE.MatchString(r.Domain) {
		return errors.New("invalid domain")
	}
	if len(r.Names) > gateway.MaxHosts+1 {
		return errors.New("too many names")
	}
	for _, n := range r.Names {
		if !strings.Contains(n, ".") || !domainRE.MatchString(n) {
			return errors.New("invalid name")
		}
	}
	return nil
}
