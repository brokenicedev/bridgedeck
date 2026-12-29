//go:build !darwin

package gateway

import (
	"net/netip"
	"syscall"
)

// bindTo is not needed: elsewhere the source address is enough.
func bindTo(netip.Addr) func(network, address string, c syscall.RawConn) error { return nil }
