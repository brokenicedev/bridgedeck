package relay

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"bridgedeck/gateway/internal/keys"
	"bridgedeck/gateway/internal/link"
)

const token = "right-token-right-token-right"

func start(t *testing.T, url, role, tok string, key keys.Key) (*link.Link, bool) {
	state := make(chan bool, 8)
	l := link.New(link.Config{URLs: func() []string { return []string{url} }, Role: role, Token: tok, Key: key, OnState: func(up bool, _ error) { state <- up }})
	go l.Run(t.Context())
	return l, <-state
}

func TestAccess(t *testing.T) {
	srv := httptest.NewServer(New(token, t.Logf))
	defer srv.Close()
	url := "ws" + strings.TrimPrefix(srv.URL, "http")
	if _, up := start(t, url, link.RoleGateway, "wrong", keys.NewPrivate()); up {
		t.Error("gateway accepted with a wrong token")
	}
	gk, mk, xk := keys.NewPrivate(), keys.NewPrivate(), keys.NewPrivate()
	gw, _ := start(t, url, link.RoleGateway, token, gk)
	mac, _ := start(t, url, link.RoleClient, "", mk)
	stranger, _ := start(t, url, link.RoleClient, "", xk)
	gw.SetAllowed([]keys.Key{mk.Public()})
	time.Sleep(200 * time.Millisecond)

	stranger.Send(gk.Public(), []byte("no"))
	stranger.Send(mk.Public(), []byte("no"))
	time.Sleep(100 * time.Millisecond)
	mac.Send(gk.Public(), []byte("yes"))
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	select {
	case p := <-gw.Packets():
		if p.Peer != mk.Public() || string(p.Data) != "yes" {
			t.Errorf("got %q from %v", p.Data, p.Peer)
		}
	case <-ctx.Done():
		t.Error("paired Mac cannot reach the gateway")
	}
	if len(mac.Packets()) != 0 {
		t.Error("a Mac reached another Mac")
	}
}

func TestStolenIdentity(t *testing.T) {
	relayKey := keys.NewPrivate()
	h := link.Hello{RelayKey: relayKey.Public(), Challenge: []byte("c")}
	a := link.NewAuth(h, link.RoleClient, "", keys.NewPrivate())
	if !a.Verify(relayKey, []byte("c")) {
		t.Error("valid proof refused")
	}
	if a.Verify(relayKey, []byte("d")) {
		t.Error("replayed proof accepted")
	}
	a.Key = keys.NewPrivate().Public()
	if a.Verify(relayKey, []byte("c")) {
		t.Error("another key accepted")
	}
}

func TestURL(t *testing.T) {
	for _, c := range []struct {
		url, role string
		ok        bool
	}{
		{"wss://r.example/relay", link.RoleGateway, true},
		{"ws://127.0.0.1:8080/relay", link.RoleGateway, true},
		{"ws://192.168.1.15:47600/relay", link.RoleGateway, false},
		{"ws://192.168.1.15:47600/relay", link.RoleClient, true},
		{"ws://[fe80::1%25en0]:47600/relay", link.RoleClient, true},
		{"ws://8.8.8.8/relay", link.RoleClient, false},
		{"ws://r.example/relay", link.RoleClient, false},
		{"", link.RoleClient, false},
	} {
		if (link.CheckURL(c.url, c.role) == nil) != c.ok {
			t.Errorf("%q as %s", c.url, c.role)
		}
	}
}
