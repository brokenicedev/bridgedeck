package bridge

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"bridgedeck/gateway/internal/discovery"
	"bridgedeck/gateway/internal/keys"
)

func TestWhoCanConnect(t *testing.T) {
	vpn := netip.MustParseAddr("172.30.10.5")
	h := localOnly(http.NotFoundHandler(), discovery.Beacon{Version: 1, Name: "PC", Key: keys.NewPrivate().Public(), Port: 1}, func() []netip.Addr { return []netip.Addr{vpn} })
	for _, c := range []struct {
		from, to string
		code     int
	}{
		{"192.168.1.4:5000", "192.168.1.15:47600", 200},   // office
		{"10.8.0.6:5000", "192.168.1.15:47600", 200},      // office VPN
		{"100.90.1.2:5000", "192.168.1.15:47600", 200},    // Tailscale
		{"[fe80::1%en0]:5000", "[fe80::2]:47600", 200},    // IPv6
		{"8.8.8.8:5000", "192.168.1.15:47600", 403},       // Internet
		{"192.168.73.110:5000", "172.30.10.5:47600", 403}, // customer
	} {
		to := net.TCPAddrFromAddrPort(netip.MustParseAddrPort(c.to))
		r := httptest.NewRequest("GET", discovery.IDPath, nil).WithContext(context.WithValue(t.Context(), http.LocalAddrContextKey, to))
		r.RemoteAddr = c.from
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.code {
			t.Errorf("%s -> %s: %d", c.from, c.to, w.Code)
		}
	}
}
