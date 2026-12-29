package gateway

import (
	"net"
	"net/netip"
	"strings"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

// FortiClient finds the connected adapter whose description contains match
// and reads its networks, DNS servers and domain.
func FortiClient(match string) Detector {
	match = strings.ToLower(match)
	return func() (VPN, error) {
		adapters, err := winipcfg.GetAdaptersAddresses(windows.AF_INET, 0)
		if err != nil {
			return VPN{}, err
		}
		var found *winipcfg.IPAdapterAddresses
		var v VPN
		for _, a := range adapters {
			for u := a.FirstUnicastAddress; u != nil; u = u.Next {
				ip, ok := toAddr(u.Address.IP())
				if !ok {
					continue
				}
				v.HostIPs = append(v.HostIPs, ip)
				if found == nil && a.OperStatus == winipcfg.IfOperStatusUp && !ip.IsLinkLocalUnicast() &&
					strings.Contains(strings.ToLower(a.Description()), match) {
					found, v.LocalIP = a, ip
				}
			}
		}
		if found == nil {
			return v, nil
		}
		v.Adapter, v.Domain = found.Description(), found.DNSSuffix()
		for d := found.FirstDNSServerAddress; d != nil; d = d.Next {
			if ip, ok := toAddr(d.Address.IP()); ok && !ip.IsUnspecified() {
				v.DNS = append(v.DNS, ip)
			}
		}
		routes, err := winipcfg.GetIPForwardTable2(windows.AF_INET)
		if err != nil {
			return VPN{}, err
		}
		for i := range routes {
			p := routes[i].DestinationPrefix.Prefix()
			if routes[i].InterfaceLUID != found.LUID || !p.IsValid() {
				continue
			}
			ip := p.Addr()
			switch {
			case p.Bits() == 0:
				v.FullTunnel = true
			case ip == v.LocalIP, ip.IsMulticast(), ip.IsLoopback(), ip == netip.AddrFrom4([4]byte{255, 255, 255, 255}):
			default:
				v.Networks = append(v.Networks, p)
			}
		}
		v.Connected = len(v.Networks) > 0 || v.FullTunnel
		return v, nil
	}
}

func toAddr(ip net.IP) (netip.Addr, bool) {
	a, ok := netip.AddrFromSlice(ip)
	a = a.Unmap()
	return a, ok && a.Is4()
}
