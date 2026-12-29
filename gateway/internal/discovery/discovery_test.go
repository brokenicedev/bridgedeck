package discovery

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"bridgedeck/gateway/internal/keys"
)

func TestAnnounceAndListen(t *testing.T) {
	if len(interfaces()) == 0 {
		t.Skip("no network")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	key := keys.NewPrivate().Public()
	go Announce(ctx, Beacon{Name: "PC\x1b[31m", Key: key, Port: 1234}, nil)
	ok := false
	Listen(ctx, func(f Found) {
		if f.Key == key {
			ok = f.Name == "PC[31m" && f.URL != ""
			cancel()
		}
	})
	if !ok {
		t.Error("announcement not received")
	}
}

func TestParse(t *testing.T) {
	good := []byte(`{"bridgedeck":1,"name":"PC","port":47600,"key":"` + keys.NewPrivate().Public().String() + `"}`)
	f, ok := parse(good, netip.MustParseAddr("fe80::1%en0"))
	if !ok || f.URL != "ws://[fe80::1%25en0]:47600/relay" || !f.IPv6 {
		t.Errorf("%v %+v", ok, f)
	}
	if _, ok := parse(good, netip.MustParseAddr("8.8.8.8")); ok {
		t.Error("announcement from the Internet accepted")
	}
	if _, ok := parse([]byte(`{"bridgedeck":1}`), netip.MustParseAddr("fe80::1%en0")); ok {
		t.Error("incomplete announcement accepted")
	}
}
