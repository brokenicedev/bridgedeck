package gateway

import (
	"context"
	"net"
	"net/netip"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/route"
	"golang.org/x/sys/unix"

	"bridgedeck/gateway/internal/routes"
)

var (
	tunnelName = regexp.MustCompile(`^(utun|ppp|ipsec|tun|tap)[0-9]+$`)
	ownNet     = netip.MustParsePrefix("198.18.0.0/15") // BridgeDeck's own interface
	sharedNet  = netip.MustParsePrefix("100.64.0.0/10") // Tailscale
)

// OpenVPN has other programs on the Mac.
func init() {
	for i, c := range Clients {
		if c.ID == "openvpn" {
			Clients[i].shortcuts = append(slices.Clone(c.shortcuts), "tunnelblick", "viscosity")
		}
	}
}

// Detect finds the VPNs connected on this Mac: the tunnel interfaces with an IPv4
// address and routes of their own. macOS uses others for itself, without addresses.
func Detect(string) Detector {
	names := map[string]string{} // by interface and address
	return func() (s Scan, err error) {
		list, err := net.Interfaces()
		if err != nil {
			return s, err
		}
		found := map[int]*VPN{}
		var order []int
		for _, i := range list {
			var local netip.Addr
			addrs, _ := i.Addrs()
			for _, a := range addrs {
				if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() {
					s.HostIPs = append(s.HostIPs, p.Addr())
					if !local.IsValid() && !p.Addr().IsLinkLocalUnicast() {
						local = p.Addr()
					}
				}
			}
			if i.Flags&net.FlagUp == 0 || !local.IsValid() || ownNet.Contains(local) || !tunnelName.MatchString(i.Name) {
				continue
			}
			found[i.Index] = &VPN{ClientID: OtherVPN, Name: i.Name, LocalIP: local}
			order = append(order, i.Index)
		}
		if len(order) == 0 {
			clear(names)
			return s, nil
		}
		for _, r := range routes.Table() {
			if v := found[r.Index]; v != nil {
				if p, ok := routePrefix(r); ok {
					v.addRoute(p)
				}
			}
		}
		dns := parseDNS(output("", "/usr/sbin/scutil", "--dns"))
		for _, i := range order {
			v := found[i]
			if v.finish(); !v.Connected {
				continue
			}
			slices.SortFunc(v.Networks, func(a, b netip.Prefix) int { return strings.Compare(a.String(), b.String()) })
			v.useDNS(dns)
			key := v.Name + " " + v.LocalIP.String()
			if _, ok := names[key]; !ok {
				if names[key] = serviceName(v.Name); names[key] == "" {
					names[key] = runningClient()
				}
			}
			v.identify(names[key])
			s.VPNs = append(s.VPNs, *v)
		}
		return s, nil
	}
}

// identify says which program made v. service is its name for macOS, if it has one.
func (v *VPN) identify(service string) {
	if sharedNet.Contains(v.LocalIP) && service == "" {
		service = "Tailscale"
	}
	v.Client = "VPN"
	if c, ok := clientOf(service, "", false); ok {
		v.ClientID, v.Client, v.Personal = c.ID, c.Name, c.Personal
	}
	if service != "" {
		v.Name = service // the interface's number changes at every connection
	}
	v.ID = v.ClientID + "/" + service
	if service == "" && len(v.Networks) > 0 {
		v.ID += v.Networks[0].String()
	}
}

// runningClient is the VPN program open now, if there is only one: some do not
// tell macOS which interface is theirs.
func runningClient() string {
	id, name := "", ""
	for path := range strings.Lines(output("", "/bin/ps", "-axo", "comm=")) {
		app, _, ok := strings.Cut(strings.TrimSpace(path), ".app/Contents/MacOS/")
		if !ok {
			continue
		}
		app = app[strings.LastIndex(app, "/")+1:]
		if c, _, ok := ClientOfShortcut(app); ok && c != id {
			if id != "" {
				return ""
			}
			id, name = c, app
		}
	}
	for _, c := range Clients {
		if c.ID == id {
			return c.Name
		}
	}
	return name
}

func routePrefix(r *route.RouteMessage) (netip.Prefix, bool) {
	if r.Flags&(unix.RTF_WASCLONED|unix.RTF_IFSCOPE|unix.RTF_REJECT|unix.RTF_BLACKHOLE) != 0 || len(r.Addrs) == 0 {
		return netip.Prefix{}, false
	}
	dst, ok := r.Addrs[0].(*route.Inet4Addr)
	if !ok {
		return netip.Prefix{}, false
	}
	bits := 32
	if r.Flags&unix.RTF_HOST == 0 {
		if len(r.Addrs) < 3 {
			return netip.Prefix{}, false
		}
		mask, ok := r.Addrs[2].(*route.Inet4Addr)
		if !ok {
			return netip.Prefix{}, false
		}
		ones, size := net.IPMask(mask.IP[:]).Size()
		if size != 32 {
			return netip.Prefix{}, false
		}
		bits = ones
	}
	return netip.PrefixFrom(netip.AddrFrom4(dst.IP), bits), true
}

// resolver is an entry of "scutil --dns".
type resolver struct {
	domain, iface string
	servers       []netip.Addr
}

func parseDNS(text string) (out []resolver) {
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "resolver #") {
			out = append(out, resolver{})
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok || len(out) == 0 {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		r := &out[len(out)-1]
		switch {
		case key == "domain", key == "search domain[0]" && r.domain == "":
			r.domain = strings.TrimSuffix(value, ".")
		case strings.HasPrefix(key, "nameserver["):
			if ip, err := netip.ParseAddr(value); err == nil && ip.Is4() {
				r.servers = append(r.servers, ip)
			}
		case key == "if_index":
			if i, j := strings.Index(value, "("), strings.Index(value, ")"); i >= 0 && j > i {
				r.iface = value[i+1 : j]
			}
		}
	}
	return
}

// useDNS takes the servers that belong to the VPN: set on its interface, or on its networks.
func (v *VPN) useDNS(list []resolver) {
	for _, r := range list {
		for _, ip := range r.servers {
			inside := slices.ContainsFunc(v.Networks, func(p netip.Prefix) bool { return p.Contains(ip) })
			if !inside && r.iface != v.Name || ownNet.Contains(ip) {
				continue
			}
			if !slices.Contains(v.DNS, ip) {
				v.DNS = append(v.DNS, ip)
			}
			if v.Domain == "" && strings.Contains(r.domain, ".") && !strings.HasSuffix(r.domain, ".arpa") {
				v.Domain = r.domain
			}
		}
	}
}

var serviceID = regexp.MustCompile(`State:/Network/Service/([^/\s]+)/IPv4`)

// serviceName is the name in System Settings, for the VPNs that have one.
func serviceName(iface string) string {
	const scutil = "/usr/sbin/scutil"
	for _, m := range serviceID.FindAllStringSubmatch(output("list State:/Network/Service/.*/IPv4\nquit\n", scutil), -1) {
		id := m[1]
		ipv4 := output("show State:/Network/Service/"+id+"/IPv4\nquit\n", scutil)
		if !regexp.MustCompile(`InterfaceName : ` + regexp.QuoteMeta(iface) + `\s`).MatchString(ipv4) {
			continue
		}
		for line := range strings.Lines(output("show Setup:/Network/Service/"+id+"\nquit\n", scutil)) {
			if name, ok := strings.CutPrefix(strings.TrimSpace(line), "UserDefinedName : "); ok {
				return name
			}
		}
	}
	return ""
}

func output(stdin string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, args[0], args[1:]...)
	c.Stdin = strings.NewReader(stdin)
	out, _ := c.Output()
	return string(out)
}
