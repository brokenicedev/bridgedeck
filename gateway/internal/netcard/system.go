package netcard

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

const dnsKey = "State:/Network/Service/BridgeDeck/DNS"

// system applies requests with the macOS network commands.
type system struct {
	utun string
	// run executes a command with the given standard input and returns its output.
	run func(stdin string, args ...string) (string, error)

	configured bool
	networks   []netip.Prefix
	domains    string // asked to the customer's DNS, separated by spaces
}

// route adds or deletes a route into the tunnel. No other route is ever touched.
func (s *system) route(verb string, p netip.Prefix) error {
	out, err := s.run("", "/sbin/route", "-n", verb, "-net", p.String(), "-interface", s.utun)
	switch {
	case strings.Contains(out, "File exists"):
		return nil
	case err != nil || strings.Contains(out, "not in table") || strings.Contains(out, "bad ") || strings.Contains(out, "unreachable"):
		return fmt.Errorf("route %s %v: %s %v", verb, p, strings.TrimSpace(out), err)
	}
	return nil
}

// apply makes the system match r. Repeating it restores what macOS removed,
// for example after a change of network.
func (s *system) apply(r request) error {
	if err := r.check(); err != nil {
		return err
	}
	if !s.configured {
		if out, err := s.run("", "/sbin/ifconfig", s.utun, "inet", r.IP.String(), r.Gateway.String(), "netmask", "255.255.255.255", "mtu", "1280", "up"); err != nil {
			return fmt.Errorf("ifconfig: %s %w", strings.TrimSpace(out), err)
		}
		s.configured = true
	}
	var errs []error
	for _, n := range slices.Clone(s.networks) {
		if !slices.Contains(r.Networks, n) {
			s.route("delete", n)
			s.networks = slices.DeleteFunc(s.networks, func(o netip.Prefix) bool { return o == n })
		}
	}
	for _, n := range r.Networks {
		if err := s.route("add", n); err != nil {
			errs = append(errs, err)
		} else if !slices.Contains(s.networks, n) {
			s.networks = append(s.networks, n)
		}
	}
	if domains := strings.TrimSpace(r.Domain + " " + strings.Join(r.Names, " ")); domains != s.domains {
		if err := s.setDNS(domains, r.Gateway); err != nil {
			errs = append(errs, err)
		} else {
			s.domains = domains
		}
	}
	return errors.Join(errs...)
}

// setDNS sends only the names of the customer's domains to the customer's DNS.
func (s *system) setDNS(domains string, server netip.Addr) error {
	script := "remove " + dnsKey + "\n"
	if domains != "" {
		script = fmt.Sprintf("d.init\nd.add ServerAddresses * %s\nd.add SupplementalMatchDomains * %s\nset %s\n", server, domains, dnsKey)
	}
	if out, err := s.run(script+"quit\n", "/usr/sbin/scutil"); err != nil {
		return fmt.Errorf("DNS: %s %w", strings.TrimSpace(out), err)
	}
	return nil
}

// undo removes everything. The interface itself disappears when it is closed.
func (s *system) undo() {
	for _, n := range s.networks {
		s.route("delete", n)
	}
	s.networks = nil
	s.setDNS("", netip.Addr{})
	s.domains = ""
}
