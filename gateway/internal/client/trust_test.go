//go:build !windows

package client

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/tun/netstack"
)

func TestSift(t *testing.T) {
	var offered []netip.Prefix
	for _, s := range []string{"192.168.1.0/24", "10.0.0.0/8", "100.64.3.0/24", "8.0.0.0/8", "203.0.113.0/24", "192.0.0.0/8", "0.0.0.0/0", "128.0.0.0/2",
		"127.0.0.0/8", "169.254.0.0/16", "198.18.77.0/24", "224.0.0.0/4", "fd00::/8"} {
		offered = append(offered, netip.MustParsePrefix(s))
	}
	use, ask := sift(offered, []netip.Prefix{netip.MustParsePrefix("203.0.113.0/24")})
	if got := fmt.Sprint(use); got != "[192.168.1.0/24 10.0.0.0/8 100.64.3.0/24 203.0.113.0/24]" {
		t.Error("use", got)
	}
	if got := fmt.Sprint(ask); got != "[8.0.0.0/8 192.0.0.0/8]" {
		t.Error("ask", got)
	}
}

func TestOwnName(t *testing.T) {
	for name, want := range map[string]bool{"cliente.local": true, "cliente.it": true, "www.cliente.it": true, "azienda": true, "cliente.co.uk": true,
		"com": false, "it": false, "IT.": false, "co.uk": false, "local": false, "": false} {
		if ownName(name) != want {
			t.Errorf("%q: %v", name, !want)
		}
	}
}

// Only answers come back from the tunnel: nobody there may open connections to this Mac.
func TestOnlyAnswers(t *testing.T) {
	me, server, stranger := netip.MustParseAddr("198.18.77.2"), netip.MustParseAddr("192.168.1.50"), netip.MustParseAddr("8.8.8.8")
	inner, _, err := netstack.CreateNetTUN([]netip.Addr{me}, nil, 1280)
	if err != nil {
		t.Fatal(err)
	}
	m := newMux(inner, me, func(ip netip.Addr) bool { return ip == server })
	defer m.Close()
	utun, mac := socketPair(t)
	m.attach(utun)
	packet := func(proto byte, src, dst netip.Addr, from, to uint16) []byte {
		p := make([]byte, 40)
		p[0], p[8], p[9] = 0x45, 64, proto
		binary.BigEndian.PutUint16(p[2:], 40)
		copy(p[12:], src.AsSlice())
		copy(p[16:], dst.AsSlice())
		binary.BigEndian.PutUint16(p[20:], from)
		binary.BigEndian.PutUint16(p[22:], to)
		p[32], p[33] = 0x50, 2
		return p
	}
	arrives := func(p []byte) bool {
		m.Write([][]byte{p}, 0)
		mac.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
		n, err := mac.Read(make([]byte, 2048))
		return err == nil && n > 0
	}
	icmp := func(src netip.Addr, kind byte) []byte {
		p := packet(1, src, me, 0, 0)
		p[20] = kind
		return p
	}
	if arrives(packet(6, server, me, 40000, 22)) || arrives(packet(17, server, me, 40000, 5353)) {
		t.Error("a server opened a connection to this Mac")
	}
	mac.Write(append([]byte{0, 0, 0, afInet}, packet(6, me, server, 50000, 80)...))
	select {
	case <-m.out:
	case <-time.After(time.Second):
		t.Fatal("the request did not leave")
	}
	if !arrives(packet(6, server, me, 80, 50000)) {
		t.Error("the answer did not arrive")
	}
	if arrives(packet(6, server, me, 81, 50000)) || arrives(packet(6, stranger, me, 80, 50000)) || arrives(packet(6, server, stranger, 80, 50000)) {
		t.Error("accepted something that is not the answer")
	}
	if !arrives(icmp(server, 3)) || arrives(icmp(server, 8)) || arrives(icmp(server, 5)) || arrives(icmp(stranger, 3)) || arrives(packet(47, server, me, 0, 0)) {
		t.Error("wrong choice of control messages")
	}
}
