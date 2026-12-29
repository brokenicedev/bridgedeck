package gateway

import (
	"net"
	"net/netip"
	"strings"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

// Detect finds the connected adapters of the known VPN clients, and those whose
// description contains custom, with their networks, DNS servers and domain.
func Detect(custom string) Detector {
	custom = strings.ToLower(custom)
	return func() (s Scan, err error) {
		adapters, err := winipcfg.GetAdaptersAddresses(windows.AF_INET, 0)
		if err != nil {
			return s, err
		}
		found := map[winipcfg.LUID]*VPN{}
		var order []winipcfg.LUID
		for _, a := range adapters {
			var local netip.Addr
			for u := a.FirstUnicastAddress; u != nil; u = u.Next {
				if ip, ok := toAddr(u.Address.IP()); ok {
					s.HostIPs = append(s.HostIPs, ip)
					if !local.IsValid() && !ip.IsLinkLocalUnicast() {
						local = ip
					}
				}
			}
			if a.OperStatus != winipcfg.IfOperStatusUp || !local.IsValid() {
				continue
			}
			c, ok := clientOf(a.Description(), a.FriendlyName(), a.IfType == winipcfg.IfTypePPP)
			if !ok && custom != "" && strings.Contains(strings.ToLower(a.Description()), custom) {
				c, ok = Client{ID: "custom", Name: "VPN"}, true
			}
			if !ok {
				continue
			}
			v := &VPN{ID: c.ID + "/" + a.FriendlyName(), ClientID: c.ID, Client: c.Name, Name: a.FriendlyName(), Personal: c.Personal,
				LocalIP: local, Domain: a.DNSSuffix()}
			for d := a.FirstDNSServerAddress; d != nil; d = d.Next {
				if ip, ok := toAddr(d.Address.IP()); ok && !ip.IsUnspecified() {
					v.DNS = append(v.DNS, ip)
				}
			}
			found[a.LUID] = v
			order = append(order, a.LUID)
		}
		routes, err := winipcfg.GetIPForwardTable2(windows.AF_INET)
		if err != nil {
			return s, err
		}
		for i := range routes {
			if v, p := found[routes[i].InterfaceLUID], routes[i].DestinationPrefix.Prefix(); v != nil && p.IsValid() {
				v.addRoute(p)
			}
		}
		for _, id := range order {
			if v := found[id]; v != nil {
				if v.finish(); v.Connected {
					s.VPNs = append(s.VPNs, *v)
				}
			}
		}
		return s, nil
	}
}

func toAddr(ip net.IP) (netip.Addr, bool) {
	a, ok := netip.AddrFromSlice(ip)
	a = a.Unmap()
	return a, ok && a.Is4()
}
