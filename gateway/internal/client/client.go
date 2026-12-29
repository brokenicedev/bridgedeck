// Package client is the Mac side of the tunnel, entirely in user space.
package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"bridgedeck/gateway/internal/gateway"
	"bridgedeck/gateway/internal/keys"
	"bridgedeck/gateway/internal/link"
	"bridgedeck/gateway/internal/pairing"
	"bridgedeck/gateway/internal/wgbind"

	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/netstack"
)

type State struct {
	PrivateKey keys.Key       `json:"private_key"`
	Gateway    keys.Key       `json:"gateway"`
	Name       string         `json:"gateway_name"`
	TunnelIP   netip.Addr     `json:"tunnel_ip"`
	GatewayIP  netip.Addr     `json:"gateway_ip"`
	Networks   []netip.Prefix `json:"networks"` // last known customer networks
	Domain     string         `json:"domain"`
	Names      []string       `json:"names,omitempty"`    // host names turned on at the PC
	Approved   []netip.Prefix `json:"approved,omitempty"` // public networks the person accepted
	Address    string         `json:"address"`            // where the PC answered last, for when announcements do not arrive
}

// exchange sends one pairing message to the gateway and returns its answer.
func exchange(ctx context.Context, urls func() []string, priv, gateway keys.Key, send func(*link.Link)) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	up, failed, replies := make(chan struct{}, 1), make(chan error, 1), make(chan []byte, 1)
	l := link.New(link.Config{URLs: urls, Role: link.RoleClient, Key: priv,
		OnState: func(ok bool, err error) {
			if ok {
				notify(up, struct{}{})
			} else {
				notify(failed, err)
			}
		},
		OnPeerGone: func(keys.Key) { notify(failed, errors.New("the PC is not ready")) },
		OnPairReply: func(from keys.Key, data []byte) {
			if from == gateway {
				notify(replies, data)
			}
		}})
	go l.Run(ctx)
	select {
	case <-up:
	case err := <-failed:
		return nil, fmt.Errorf("connection: %w", err)
	case <-ctx.Done():
		return nil, link.ErrNotFound
	}
	send(l)
	select {
	case data := <-replies:
		return data, nil
	case err := <-failed:
		return nil, fmt.Errorf("connection: %w", err)
	case <-ctx.Done():
		return nil, errors.New("the gateway does not answer")
	}
}

func notify[T any](c chan T, v T) {
	select {
	case c <- v:
	default:
	}
}

// Ask makes the gateway show a code for this Mac.
func Ask(ctx context.Context, urls func() []string, priv, gateway keys.Key, name string) error {
	_, err := exchange(ctx, urls, priv, gateway, func(l *link.Link) { l.SendPairAsk(gateway, name) })
	return err
}

// Pair completes the exchange with the code shown by the gateway, using the key given to Ask.
func Pair(ctx context.Context, urls func() []string, priv, gateway keys.Key, name, text string) (State, error) {
	code, err := pairing.ParseCode(text, gateway, priv.Public())
	if err != nil {
		return State{}, err
	}
	msg, nonce := code.SealRequest(priv.Public(), name)
	data, err := exchange(ctx, urls, priv, gateway, func(l *link.Link) { l.SendPair(gateway, msg) })
	if err != nil {
		return State{}, err
	}
	r, err := code.OpenReply(gateway, priv.Public(), nonce, data)
	if err != nil {
		return State{}, err
	}
	return State{PrivateKey: priv, Gateway: gateway, Name: r.Name, TunnelIP: r.TunnelIP, GatewayIP: r.GatewayIP}, nil
}

type Client struct {
	link *link.Link
	dev  *device.Device
	net  *netstack.Net
	mux  *muxTun

	mu  sync.RWMutex
	st  State
	ask []netip.Prefix
}

// Events report what happens to the connection. They must not block.
type Events struct {
	Relay    func(up bool, err error)
	PeerGone func() // the gateway is offline, or this Mac is no longer paired
	Log      func(format string, args ...any)
}

// New starts the tunnel. It works until ctx ends.
func New(ctx context.Context, urls func() []string, st State, ev Events) (*Client, error) {
	st.Networks, _ = sift(st.Networks, st.Approved) // saved by an earlier version, perhaps
	c := &Client{st: st}
	var gone time.Time
	c.link = link.New(link.Config{URLs: urls, Role: link.RoleClient, Key: st.PrivateKey,
		OnState: ev.Relay,
		OnPeerGone: func(keys.Key) {
			if time.Since(gone) > 30*time.Second {
				gone = time.Now()
				ev.PeerGone()
			}
		}})
	tun, tnet, err := netstack.CreateNetTUN([]netip.Addr{st.TunnelIP}, []netip.Addr{st.GatewayIP}, gateway.MTU)
	if err != nil {
		return nil, err
	}
	c.net = tnet
	c.mux = newMux(tun, st.TunnelIP, func(ip netip.Addr) bool { return ip == st.GatewayIP || customer(c.State(), ip) })
	c.dev = device.NewDevice(c.mux, wgbind.New(c.link), &device.Logger{Verbosef: device.DiscardLogf, Errorf: ev.Log})
	err = c.dev.IpcSet(fmt.Sprintf("private_key=%s\npublic_key=%s\nendpoint=%s\nallowed_ip=0.0.0.0/0\npersistent_keepalive_interval=25\n",
		st.PrivateKey.Hex(), st.Gateway.Hex(), st.Gateway.Hex()))
	if err == nil {
		err = c.dev.Up()
	}
	if err != nil {
		c.dev.Close()
		return nil, err
	}
	go c.link.Run(ctx)
	go func() { <-ctx.Done(); c.dev.Close() }()
	return c, nil
}

// Refresh asks the gateway for its status. The last known networks are kept
// when the VPN is down, so customer addresses never fall back to the local network.
func (c *Client) Refresh(ctx context.Context) (gateway.Status, State, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var s gateway.Status
	h := http.Client{Transport: &http.Transport{DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			return c.net.DialContext(ctx, "tcp", addr)
		}}}
	req, err := http.NewRequestWithContext(ctx, "GET", "http://"+c.State().GatewayIP.String()+"/status", nil)
	if err != nil {
		return s, c.State(), err
	}
	res, err := h.Do(req)
	if err != nil {
		return s, c.State(), err
	}
	defer res.Body.Close()
	if err := json.NewDecoder(res.Body).Decode(&s); err != nil {
		return s, c.State(), err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if ip, ok := urlIP(c.link.URL()); ok && ip.Is4() {
		c.st.Address = ip.String()
	}
	if len(s.VPN.Networks) > 0 {
		c.st.Networks, c.ask = sift(s.VPN.Networks, c.st.Approved)
		if c.st.Domain = s.VPN.Domain; !ownName(c.st.Domain) {
			c.st.Domain = ""
		}
	}
	c.st.Names = ownNames(s.Names)
	return s, c.st, nil
}

// Ask lists the public networks that the PC offers and the person has not accepted.
func (c *Client) Ask() []netip.Prefix {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.ask
}

// Attach also serves a macOS utun interface, which it closes at the end; nil stops.
func (c *Client) Attach(utun *os.File) { c.mux.attach(utun) }

func (c *Client) State() State {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.st
}

// Dial sends customer addresses through the tunnel and everything else directly.
func (c *Client) Dial(ctx context.Context, host string, port uint16) (net.Conn, error) {
	st := c.State()
	if len(st.Networks) == 0 {
		return nil, errors.New("customer networks not known yet")
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if customer(st, ip) {
			return c.net.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(ip, port))
		}
	} else {
		name := strings.TrimSuffix(host, ".")
		saved := slices.Contains(st.Names, strings.ToLower(name))
		if !saved && !strings.Contains(name, ".") && st.Domain != "" && name != "localhost" {
			name += "." + st.Domain
		}
		internal := saved || st.Domain != "" && strings.HasSuffix(strings.ToLower(name), "."+strings.ToLower(st.Domain))
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		addrs, err := c.net.LookupContextHost(rctx, name)
		cancel()
		if err != nil && internal {
			return nil, err
		}
		for _, a := range addrs {
			if ip, err := netip.ParseAddr(a); err == nil && customer(st, ip) {
				return c.net.DialContextTCPAddrPort(ctx, netip.AddrPortFrom(ip, port))
			}
		}
	}
	var d net.Dialer
	return d.DialContext(ctx, "tcp", net.JoinHostPort(host, fmt.Sprint(port)))
}

// Conflicts lists the customer networks that overlap this Mac's own networks.
func Conflicts(networks []netip.Prefix) []netip.Prefix {
	out := []netip.Prefix{}
	addrs, _ := net.InterfaceAddrs()
	for _, n := range networks {
		if slices.ContainsFunc(addrs, func(a net.Addr) bool {
			p, err := netip.ParsePrefix(a.String())
			return err == nil && !p.Addr().IsLoopback() && p.Overlaps(n)
		}) {
			out = append(out, n)
		}
	}
	return out
}

func customer(st State, ip netip.Addr) bool {
	return slices.ContainsFunc(st.Networks, func(p netip.Prefix) bool { return p.Contains(ip.Unmap()) })
}
