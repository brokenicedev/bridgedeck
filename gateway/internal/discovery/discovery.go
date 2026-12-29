// Package discovery lets Macs find the gateway on the local network.
//
// The gateway announces itself by multicast. IPv6 link-local comes first: a VPN
// that takes over the office's IPv4 range (192.168.1.0/24, for example) does not
// touch it. Announcements are not trusted: pairing and WireGuard check the key.
package discovery

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"bridgedeck/gateway/internal/keys"

	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

const (
	udpPort     = 47601
	DefaultPort = 47600 // where the gateway waits for the Macs
	IDPath      = "/id" // answers with the gateway's Beacon
	Interval    = 1500 * time.Millisecond
)

var (
	group6 = net.ParseIP("ff02::bd:4dec")
	group4 = net.IPv4(239, 255, 77, 77)
)

type Beacon struct {
	Version int      `json:"bridgedeck"`
	Name    string   `json:"name"`
	Key     keys.Key `json:"key"`
	Port    int      `json:"port"`
}

// Valid reports whether b is complete.
func (b Beacon) Valid() bool {
	return b.Version == 1 && !b.Key.IsZero() && b.Port > 0 && b.Port <= 65535
}

// URL is the meeting point at an address.
func URL(ip netip.Addr, port int) string {
	u := url.URL{Scheme: "ws", Host: netip.AddrPortFrom(ip, uint16(port)).String(), Path: "/relay"}
	return u.String()
}

// Found is an announcement with the address it came from.
type Found struct {
	Name string
	Key  keys.Key
	URL  string
	IPv6 bool
}

// Announce sends b on every local network until ctx ends. skip excludes interfaces, such as the VPN.
func Announce(ctx context.Context, b Beacon, skip func(net.Interface) bool) error {
	b.Version = 1
	msg, err := json.Marshal(b)
	if err != nil {
		return err
	}
	c6, err6 := net.ListenPacket("udp6", "[::]:0")
	c4, err4 := net.ListenPacket("udp4", "0.0.0.0:0")
	if err6 != nil && err4 != nil {
		return err6
	}
	var p6 *ipv6.PacketConn
	var p4 *ipv4.PacketConn
	if err6 == nil {
		defer c6.Close()
		p6 = ipv6.NewPacketConn(c6)
		p6.SetMulticastHopLimit(1)
		p6.SetMulticastLoopback(true)
	}
	if err4 == nil {
		defer c4.Close()
		p4 = ipv4.NewPacketConn(c4)
		p4.SetMulticastTTL(1)
		p4.SetMulticastLoopback(true)
	}
	tick := time.NewTicker(Interval)
	defer tick.Stop()
	for {
		for _, i := range interfaces() {
			if skip != nil && skip(i) {
				continue
			}
			// Errors are normal: an interface may lack IPv4 or IPv6.
			if p6 != nil {
				p6.WriteTo(msg, &ipv6.ControlMessage{IfIndex: i.Index}, &net.UDPAddr{IP: group6, Port: udpPort, Zone: i.Name})
			}
			if p4 != nil && p4.SetMulticastInterface(&i) == nil {
				p4.WriteTo(msg, nil, &net.UDPAddr{IP: group4, Port: udpPort})
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

// Listen calls found for every announcement until ctx ends.
func Listen(ctx context.Context, found func(Found)) error {
	lc := net.ListenConfig{Control: reusePort}
	c6, err6 := lc.ListenPacket(ctx, "udp6", fmt.Sprintf("[::]:%d", udpPort))
	c4, err4 := lc.ListenPacket(ctx, "udp4", fmt.Sprintf("0.0.0.0:%d", udpPort))
	if err6 != nil && err4 != nil {
		return err6
	}
	join := func() {
		for _, i := range interfaces() { // already joined is an error, and fine
			if err6 == nil {
				ipv6.NewPacketConn(c6).JoinGroup(&i, &net.UDPAddr{IP: group6})
			}
			if err4 == nil {
				ipv4.NewPacketConn(c4).JoinGroup(&i, &net.UDPAddr{IP: group4})
			}
		}
	}
	results := make(chan Found)
	read := func(c net.PacketConn) {
		buf := make([]byte, 2048)
		for {
			n, from, err := c.ReadFrom(buf)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				time.Sleep(100 * time.Millisecond)
				continue
			}
			if f, ok := parse(buf[:n], from.(*net.UDPAddr).AddrPort().Addr()); ok {
				select {
				case results <- f:
				case <-ctx.Done():
					return
				}
			}
		}
	}
	if err6 == nil {
		defer c6.Close()
		go read(c6)
	}
	if err4 == nil {
		defer c4.Close()
		go read(c4)
	}
	join()
	tick := time.NewTicker(3 * time.Second) // follow network changes
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			join()
		case f := <-results:
			found(f)
		}
	}
}

func parse(msg []byte, from netip.Addr) (Found, bool) {
	var b Beacon
	from = from.Unmap()
	if json.Unmarshal(msg, &b) != nil || !b.Valid() || !Local(from) {
		return Found{}, false
	}
	return Found{Name: CleanName(b.Name, "PC"), Key: b.Key, URL: URL(from, b.Port), IPv6: from.Is6()}, true
}

// shared is used by some VPNs, such as Tailscale.
var shared = netip.MustParsePrefix("100.64.0.0/10")

// Local reports whether ip belongs to a local network or a VPN.
func Local(ip netip.Addr) bool {
	ip = ip.Unmap()
	return shared.Contains(ip) || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsPrivate()
}

func interfaces() (out []net.Interface) {
	all, _ := net.Interfaces()
	for _, i := range all {
		if i.Flags&net.FlagUp != 0 && i.Flags&net.FlagMulticast != 0 && i.Flags&(net.FlagLoopback|net.FlagPointToPoint) == 0 {
			out = append(out, i)
		}
	}
	return
}

// CleanName keeps names from the network from writing control codes to a terminal.
func CleanName(s, fallback string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < ' ' || r >= 0x7f && r < 0xa0 || r >= 0x200b && r <= 0x200f || r >= 0x202a && r <= 0x202e {
			return -1
		}
		return r
	}, s))
	if r := []rune(s); len(r) > 40 {
		s = string(r[:40])
	}
	if s == "" {
		return fallback
	}
	return s
}
