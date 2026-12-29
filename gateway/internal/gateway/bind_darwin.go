package gateway

import (
	"errors"
	"net"
	"net/netip"
	"syscall"

	"golang.org/x/sys/unix"
)

// bindTo keeps a connection on the VPN's interface: on macOS the source address
// alone does not choose it.
func bindTo(local netip.Addr) func(network, address string, c syscall.RawConn) error {
	return func(_, _ string, c syscall.RawConn) error {
		i, err := interfaceOf(local)
		if err != nil {
			return err
		}
		var serr error
		if err := c.Control(func(fd uintptr) {
			serr = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BOUND_IF, i)
		}); err != nil {
			return err
		}
		return serr
	}
}

func interfaceOf(ip netip.Addr) (int, error) {
	list, err := net.Interfaces()
	if err != nil {
		return 0, err
	}
	for _, i := range list {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr() == ip {
				return i.Index, nil
			}
		}
	}
	return 0, errors.New("the VPN is not connected anymore")
}
