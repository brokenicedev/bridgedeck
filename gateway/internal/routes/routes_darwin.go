// Package routes reads the system's routing table.
package routes

import (
	"golang.org/x/net/route"
	"golang.org/x/sys/unix"
)

// Table returns the active IPv4 routes.
func Table() (out []*route.RouteMessage) {
	rib, err := route.FetchRIB(unix.AF_INET, route.RIBTypeRoute, 0)
	if err != nil {
		return
	}
	msgs, _ := route.ParseRIB(route.RIBTypeRoute, rib)
	for _, m := range msgs {
		if r, ok := m.(*route.RouteMessage); ok && r.Flags&unix.RTF_UP != 0 {
			out = append(out, r)
		}
	}
	return
}
