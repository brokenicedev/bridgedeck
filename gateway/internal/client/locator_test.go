package client

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"bridgedeck/gateway/internal/discovery"
	"bridgedeck/gateway/internal/keys"
)

// fakePC answers with key, or like an old version when it is zero.
func fakePC(t *testing.T, key keys.Key) string {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if key.IsZero() || r.URL.Path != discovery.IDPath {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(discovery.Beacon{Version: 1, Name: "PC", Key: key, Port: 1})
	}))
	t.Cleanup(s.Close)
	return s.Listener.Addr().String()
}

func TestLocator(t *testing.T) {
	key, other := keys.NewPrivate().Public(), keys.NewPrivate().Public()
	right, wrong, old := fakePC(t, key), fakePC(t, other), fakePC(t, keys.Key{})
	ws := func(a string) string { return "ws://" + a + "/relay" }
	dead := "127.0.0.1:1"
	for _, c := range []struct {
		name      string
		hints     []string
		announced string
		want      string
	}{
		{"remembered address, no announcement", []string{dead, right}, "", ws(right)},
		{"address now used by another PC", []string{wrong}, "", ""},
		{"address of an unknown program", []string{old}, "", ""},
		{"announced by an old version", nil, old, ws(old)},
		{"announced but unreachable, remembered works", []string{right}, dead, ws(right)},
		{"only unreachable", nil, dead, ws(dead)},
		{"address on the Internet", []string{"8.8.8.8"}, "", ""},
	} {
		l := NewLocator(c.hints...)
		if c.announced != "" {
			l.Add(discovery.Found{Key: key, URL: ws(c.announced)})
		}
		l.Add(discovery.Found{Key: other, URL: ws(wrong)})
		if got := strings.Join(l.URLs(key)(), " "); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	l := NewLocator("192.168.250.250:1")
	l.URLs(key)()
	if a := l.Addresses(key); len(a) != 1 || a[0] != netip.MustParseAddr("192.168.250.250") {
		t.Errorf("addresses to keep out of the tunnel: %v", a)
	}
	if b, err := Identify(t.Context(), right); err != nil || b.Key != key {
		t.Error(b, err)
	}
	if _, err := Identify(t.Context(), "8.8.8.8"); err == nil {
		t.Error("Internet address accepted")
	}
}
