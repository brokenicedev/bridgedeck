package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"bridgedeck/gateway/internal/discovery"
	"bridgedeck/gateway/internal/keys"
	"bridgedeck/gateway/internal/link"
)

// Locator finds the gateways: by their announcements on the local network and,
// where those do not arrive (an office VPN), at the addresses in Hints.
type Locator struct {
	mu    sync.Mutex
	seen  map[string]sighting // by URL
	hints []string            // addresses or names of the PC, best first
	tried map[netip.Addr]bool
}

type sighting struct {
	discovery.Found
	at time.Time
}

const (
	checkTimeout  = 3 * time.Second
	beaconTimeout = 5 * discovery.Interval
)

func NewLocator(hints ...string) *Locator {
	l := &Locator{seen: map[string]sighting{}, tried: map[netip.Addr]bool{}}
	for _, h := range hints {
		if h != "" && !slices.Contains(l.hints, h) {
			l.hints = append(l.hints, h)
		}
	}
	return l
}

// Add records an announcement.
func (l *Locator) Add(f discovery.Found) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seen[f.URL] = sighting{f, time.Now()}
	for u, s := range l.seen {
		if time.Since(s.at) > beaconTimeout {
			delete(l.seen, u)
		}
	}
}

// Announced lists the gateways heard now.
func (l *Locator) Announced() (out []discovery.Found) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, s := range l.seen {
		if time.Since(s.at) <= beaconTimeout {
			out = append(out, s.Found)
		}
	}
	slices.SortFunc(out, func(a, b discovery.Found) int { return strings.Compare(a.URL, b.URL) })
	return
}

// Addresses lists the IPv4 addresses where gateway is, or was looked for. They must
// never enter the tunnel: it could not start or come back.
func (l *Locator) Addresses(gateway keys.Key) (out []netip.Addr) {
	for _, f := range l.Announced() {
		if f.Key == gateway {
			l.remember(f.URL)
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for ip := range l.tried {
		out = append(out, ip)
	}
	slices.SortFunc(out, netip.Addr.Compare)
	return
}

func (l *Locator) remember(raw string) {
	if ip, ok := urlIP(raw); ok && ip.Is4() {
		l.mu.Lock()
		l.tried[ip] = true
		l.mu.Unlock()
	}
}

func urlIP(raw string) (netip.Addr, bool) {
	u, err := url.Parse(raw)
	if err != nil {
		return netip.Addr{}, false
	}
	ip, err := netip.ParseAddr(u.Hostname())
	return ip, err == nil
}

// URLs returns a function that finds the address of gateway that answers first.
func (l *Locator) URLs(gateway keys.Key) func() []string {
	return func() []string {
		ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
		defer cancel()
		type result struct {
			url string
			ok  bool
		}
		results := make(chan result, 64)
		var wg sync.WaitGroup
		check := func(u string, announced bool) {
			l.remember(u)
			wg.Go(func() {
				b, err := identify(ctx, u)
				// An announced address already told its key. Any other could now
				// belong to a different computer.
				results <- result{u, err == nil && b.Key == gateway || announced && errors.Is(err, errNoIdentity)}
			})
		}
		var announced []string
		for _, f := range l.Announced() {
			if f.Key == gateway && len(announced) < 16 {
				announced = append(announced, f.URL)
				check(f.URL, true)
			}
		}
		for _, h := range l.hints {
			wg.Go(func() {
				for _, u := range resolve(ctx, h) {
					check(u, false)
				}
			})
		}
		go func() { wg.Wait(); close(results) }()
		for r := range results {
			if r.ok {
				return []string{r.url}
			}
		}
		return announced // let the connection explain what is wrong
	}
}

// Identify asks who is at an address typed by the user.
func Identify(ctx context.Context, host string) (discovery.Beacon, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*checkTimeout)
	defer cancel()
	urls := resolve(ctx, host)
	if len(urls) == 0 {
		return discovery.Beacon{}, errors.New("not a local address")
	}
	err := link.ErrNotFound
	for _, u := range urls {
		b, e := identify(ctx, u)
		if e == nil {
			return b, nil
		}
		err = e
	}
	return discovery.Beacon{}, err
}

// resolve turns an address or name into URLs, leaving out what is not a private network.
func resolve(ctx context.Context, host string) (out []string) {
	port := discovery.DefaultPort
	if a, err := netip.ParseAddrPort(host); err == nil {
		host, port = a.Addr().String(), int(a.Port())
	}
	ips := []netip.Addr{}
	if ip, err := netip.ParseAddr(host); err == nil {
		ips = append(ips, ip)
	} else {
		ips, _ = net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
	}
	for _, ip := range ips {
		if ip = ip.Unmap(); (ip.IsLoopback() || discovery.Local(ip)) && len(out) < 8 {
			out = append(out, discovery.URL(ip, port))
		}
	}
	return
}

var (
	errNoIdentity = errors.New("bridgedeck.exe is too old")
	identityHTTP  = &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
)

func identify(ctx context.Context, relay string) (b discovery.Beacon, err error) {
	req, err := http.NewRequestWithContext(ctx, "GET", "http"+strings.TrimSuffix(strings.TrimPrefix(relay, "ws"), "/relay")+discovery.IDPath, nil)
	if err != nil {
		return b, err
	}
	res, err := identityHTTP.Do(req)
	if err != nil {
		return b, link.ErrNotFound
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	if res.StatusCode != http.StatusOK || json.Unmarshal(body, &b) != nil || !b.Valid() {
		return b, errNoIdentity
	}
	b.Name = discovery.CleanName(b.Name, "PC")
	return b, nil
}
