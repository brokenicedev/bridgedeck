// Package gateway runs on the Windows PC: it ends the Macs' WireGuard tunnels
// and reopens their connections through its VPN.
package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"bridgedeck/gateway/internal/discovery"
	"bridgedeck/gateway/internal/keys"
	"bridgedeck/gateway/internal/link"
	"bridgedeck/gateway/internal/pairing"
	"bridgedeck/gateway/internal/state"
	"bridgedeck/gateway/internal/version"
	"bridgedeck/gateway/internal/wgbind"

	"golang.zx2c4.com/wireguard/device"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
)

// The tunnel uses a range reserved for benchmarks (RFC 2544), so it does not
// meet home, office or customer networks.
var (
	TunnelNet = netip.MustParsePrefix("198.18.77.0/24")
	GatewayIP = netip.MustParseAddr("198.18.77.1")
)

type Peer struct {
	Name  string     `json:"name"`
	Key   keys.Key   `json:"key"`
	IP    netip.Addr `json:"ip"`
	Added time.Time  `json:"added"`
}

// State is saved on disk. It contains the private key.
type State struct {
	PrivateKey keys.Key   `json:"private_key"`
	Adapter    string     `json:"adapter"` // text to look for in the adapter description of an unknown VPN
	VPN        string     `json:"vpn"`     // last one chosen, for when several are connected
	Peers      []Peer     `json:"peers"`
	Saved      []Saved    `json:"saved,omitempty"`
	HostLists  []HostList `json:"host_lists,omitempty"`
}

// Status is served to paired Macs, inside the tunnel, at http://198.18.77.1/status.
type Status struct {
	Name     string   `json:"name"`
	Version  int64    `json:"version,omitempty"`  // of bridgedeck.exe
	Platform string   `json:"platform,omitempty"` // "mac" when a Mac shares its VPN
	VPN      VPN      `json:"vpn"`
	Names    []string `json:"names,omitempty"` // of the host lists that are on
}

type Options struct {
	Name     string
	RelayURL string
	Token    string
	Path     string // state file
	State    State
	Detector Detector
	Platform string // for Status
	Log      func(format string, args ...any)
	OnPair   func(PairEvent)                                                                                   // optional
	Dial     func(ctx context.Context, network string, local netip.Addr, dst netip.AddrPort) (net.Conn, error) // tests only
}

// PairEvent tells the person at this PC about a pairing.
type PairEvent struct {
	Mac     string
	Code    string // to type on the Mac; empty when the pairing ended
	Expires time.Time
	Message string // problem with the last attempt, or the result
	Paired  bool
}

type Gateway struct {
	name     string
	platform string
	path     string
	detect   Detector
	log      func(string, ...any)
	onPair   func(PairEvent)
	dialer   func(context.Context, string, netip.Addr, netip.AddrPort) (net.Conn, error)
	link     *link.Link
	tun      *netTun
	dev      *device.Device
	udpSlots chan struct{}

	mu      sync.RWMutex
	state   State
	vpn     VPN // in use
	scan    Scan
	choice  chooser
	hosts   []Host                // names in use
	conns   map[net.Conn]struct{} // open to the customer
	online  bool
	pending map[keys.Key]*pendingCode
}

// pendingCode is a code shown on this PC for one Mac.
type pendingCode struct {
	mac      string
	text     string
	code     pairing.Code
	expires  time.Time
	failures int
}

const maxPending = 5

func New(o Options) (*Gateway, error) {
	g := &Gateway{name: o.Name, platform: o.Platform, path: o.Path, state: o.State, detect: o.Detector, log: o.Log,
		dialer: o.Dial, udpSlots: make(chan struct{}, maxUDPSessions), pending: map[keys.Key]*pendingCode{},
		choice: chooser{preferred: o.State.VPN}, conns: map[net.Conn]struct{}{}, hosts: merge(o.State.HostLists)}
	if g.onPair = o.OnPair; g.onPair == nil {
		g.onPair = func(PairEvent) {}
	}
	if g.dialer == nil {
		g.dialer = systemDial
	}
	pairs := make(chan func(), 8)
	queue := func(f func()) { // Argon2 is slow: keep it off the read loop
		select {
		case pairs <- f:
		default:
		}
	}
	g.link = link.New(link.Config{URLs: func() []string { return []string{o.RelayURL} }, Token: o.Token,
		Role: link.RoleGateway, Key: o.State.PrivateKey, OnState: g.linkState,
		OnPairAsk: func(from keys.Key, name []byte) { queue(func() { g.showCode(from, string(name)) }) },
		OnPair:    func(from keys.Key, payload []byte) { queue(func() { g.handlePair(from, payload) }) }})
	go func() {
		for f := range pairs {
			f()
		}
	}()
	var err error
	if g.tun, err = newNetTun(GatewayIP); err != nil {
		return nil, err
	}
	g.installForwarders()
	g.dev = device.NewDevice(g.tun, wgbind.New(g.link), &device.Logger{
		Verbosef: device.DiscardLogf,
		Errorf:   func(f string, a ...any) { g.log("WireGuard: "+f, a...) },
	})
	conf := "private_key=" + o.State.PrivateKey.Hex() + "\n"
	for _, p := range o.State.Peers {
		conf += peerConfig(p)
	}
	if err := g.dev.IpcSet(conf); err != nil {
		return nil, err
	}
	return g, nil
}

func peerConfig(p Peer) string {
	return fmt.Sprintf("public_key=%s\nendpoint=%s\nreplace_allowed_ips=true\nallowed_ip=%s/32\n", p.Key.Hex(), p.Key.Hex(), p.IP)
}

// Run works until ctx ends.
func (g *Gateway) Run(ctx context.Context) error {
	defer g.dev.Close()
	g.refreshVPN(true)
	if err := g.dev.Up(); err != nil {
		return err
	}
	l, err := gonet.ListenTCP(g.tun.stack, tcpip.FullAddress{NIC: nicID, Addr: tcpip.AddrFrom4(GatewayIP.As4()), Port: 80}, ipv4.ProtocolNumber)
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		v := g.VPN()
		if v.SavedName != "" {
			v.Client = v.SavedName
		}
		st := Status{Name: g.name, Version: version.Exe(), Platform: g.platform, VPN: v}
		for _, h := range g.Hosts() {
			st.Names = append(st.Names, h.Name)
		}
		json.NewEncoder(w).Encode(st)
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute}
	go srv.Serve(l)
	defer srv.Close()

	g.link.SetAllowed(g.peerKeys())
	go g.link.Run(ctx)
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			g.refreshVPN(false)
		}
	}
}

func (g *Gateway) linkState(up bool, err error) {
	g.mu.Lock()
	changed := g.online != up
	g.online = up
	g.mu.Unlock()
	if !up && changed {
		g.log("Punto d'incontro scollegato (%v), riprovo.", err)
	}
}

func (g *Gateway) refreshVPN(first bool) {
	scan, err := g.detect()
	if err != nil {
		scan = Scan{} // unknown: nothing passes
	}
	g.mu.Lock()
	g.applyVPN(scan, err == nil, first)
	g.mu.Unlock()
	if err != nil && first {
		g.log("Non riesco a leggere le VPN: %v", err)
	}
}

// applyVPN chooses among the VPNs found. g.mu must be held.
func (g *Gateway) applyVPN(scan Scan, ok, first bool) {
	old, oldCount := g.vpn, len(g.scan.VPNs)
	for i := range scan.VPNs {
		scan.VPNs[i].name(g.state.Saved)
	}
	g.scan = scan
	v := VPN{}
	if ok { // after an error the choice stays as it was
		if p := g.choice.pick(scan.VPNs); p != nil {
			v = *p
		}
	}
	v.HostIPs = scan.HostIPs
	g.vpn = v
	if old.ID != v.ID || old.LocalIP != v.LocalIP {
		// What was open belongs to another customer, or no longer works.
		for c := range g.conns {
			c.Close()
		}
	}
	if !first && old.ID == v.ID && slices.Equal(old.Networks, v.Networks) && (v.Connected || oldCount == len(scan.VPNs)) {
		return
	}
	switch {
	case v.Connected && len(v.Networks) == 0:
		g.log("%s è connesso, ma manda tutto il traffico al cliente senza dire quali reti ha: non è ancora supportato.", v.Client)
	case v.Connected && v.Domain != "":
		g.log("%s connesso: %d reti del cliente, dominio %s.", v.Client, len(v.Networks), v.Domain)
	case v.Connected:
		g.log("%s connesso: %d reti del cliente.", v.Client, len(v.Networks))
	case len(scan.VPNs) > 0:
		g.log("Nessuna VPN in uso: scegli nella finestra quale usare.")
	default:
		g.log("Nessuna VPN connessa: connettila per raggiungere il cliente.")
	}
}

// VPNs lists the connected VPNs, in use or not.
func (g *Gateway) VPNs() []VPN {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return slices.Clone(g.scan.VPNs)
}

// UseVPN sends the Macs to another connected VPN, and remembers it.
func (g *Gateway) UseVPN(id string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !slices.ContainsFunc(g.scan.VPNs, func(v VPN) bool { return v.ID == id }) {
		return errors.New("questa VPN non è più connessa")
	}
	g.choice.preferred = id
	g.choice.use(id, g.scan.VPNs)
	g.applyVPN(g.scan, true, false)
	g.state.VPN = id
	return state.Save(g.path, g.state)
}

// CustomerIPs lists this PC's addresses on the customers' networks.
func (g *Gateway) CustomerIPs() (out []netip.Addr) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	for _, v := range g.scan.VPNs {
		if v.LocalIP.IsValid() && (!v.Personal || v.ID == g.vpn.ID) {
			out = append(out, v.LocalIP)
		}
	}
	return
}

// track closes conn when the VPN changes. The returned function forgets it.
func (g *Gateway) track(conn net.Conn) func() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.conns[conn] = struct{}{}
	if from, err := netip.ParseAddrPort(conn.LocalAddr().String()); err == nil && g.vpn.LocalIP.IsValid() && from.Addr().Unmap() != g.vpn.LocalIP {
		conn.Close() // changed while connecting
	}
	return func() {
		g.mu.Lock()
		delete(g.conns, conn)
		g.mu.Unlock()
	}
}

func (g *Gateway) VPN() VPN {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.vpn
}

func (g *Gateway) Online() bool {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.online
}

func (g *Gateway) Peers() []Peer {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return slices.Clone(g.state.Peers)
}

// Connected lists the Macs heard recently: WireGuard renews keys every two minutes.
func (g *Gateway) Connected() map[keys.Key]bool {
	out := map[keys.Key]bool{}
	conf, err := g.dev.IpcGet()
	if err != nil {
		return out
	}
	var key keys.Key
	for line := range strings.Lines(conf) {
		k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch k {
		case "public_key":
			key, _ = keys.ParseHex(v)
		case "last_handshake_time_sec":
			if sec, _ := strconv.ParseInt(v, 10, 64); sec > 0 && time.Since(time.Unix(sec, 0)) < 3*time.Minute {
				out[key] = true
			}
		}
	}
	return out
}

func (g *Gateway) peerKeys() (out []keys.Key) {
	for _, p := range g.Peers() {
		out = append(out, p.Key)
	}
	return
}

func (g *Gateway) peerName(ip netip.Addr) string {
	for _, p := range g.Peers() {
		if p.IP == ip {
			return p.Name
		}
	}
	return ip.String()
}

// showCode answers a Mac that asks to pair: whoever sits at this PC reads the code.
func (g *Gateway) showCode(from keys.Key, name string) {
	name = discovery.CleanName(name, "Mac")
	now := time.Now()
	g.mu.Lock()
	for k, p := range g.pending {
		if now.After(p.expires) {
			delete(g.pending, k)
		}
	}
	p := g.pending[from]
	if p == nil && len(g.pending) < maxPending {
		text := pairing.NewCode()
		code, _ := pairing.ParseCode(text, g.state.PrivateKey.Public(), from)
		p = &pendingCode{mac: name, text: text, code: code, expires: now.Add(pairing.Lifetime)}
		g.pending[from] = p
	}
	g.mu.Unlock()
	if p == nil {
		g.log("Troppe richieste di associazione: riprova tra qualche minuto.")
		return
	}
	g.log("Il Mac \"%s\" vuole collegarsi. Se sei tu, scrivi sul Mac questo codice:\n\n        %s\n", name, p.text)
	g.onPair(PairEvent{Mac: name, Code: p.text, Expires: p.expires})
	g.link.SendPairReply(from, []byte("shown"))
}

func (g *Gateway) handlePair(from keys.Key, payload []byte) {
	g.mu.Lock()
	p := g.pending[from]
	if p == nil || time.Now().After(p.expires) {
		g.mu.Unlock()
		g.link.SendPairReply(from, nil)
		return
	}
	req, err := p.code.OpenRequest(from, payload)
	if err != nil {
		p.failures++
		blocked := p.failures >= pairing.MaxFailures
		if blocked {
			delete(g.pending, from)
		}
		g.mu.Unlock()
		g.link.SendPairReply(from, nil)
		if blocked {
			g.log("Troppi codici sbagliati: ripeti l'associazione dal Mac.")
			g.onPair(PairEvent{Mac: p.mac, Message: "Troppi codici sbagliati: ripeti l'associazione dal Mac."})
		} else {
			g.log("Codice sbagliato, riprova sul Mac.")
			g.onPair(PairEvent{Mac: p.mac, Code: p.text, Expires: p.expires, Message: "Codice sbagliato, riprova sul Mac."})
		}
		return
	}
	peer, err := g.addPeer(from, req.Name)
	if err == nil {
		delete(g.pending, from)
	}
	pub := g.state.PrivateKey.Public()
	g.mu.Unlock()
	if err != nil {
		g.log("Associazione non riuscita: %v", err)
		g.link.SendPairReply(from, nil)
		return
	}
	g.link.SetAllowed(g.peerKeys())
	g.link.SendPairReply(from, p.code.SealReply(pub, from, req.Nonce,
		pairing.Reply{Name: g.name, TunnelIP: peer.IP, GatewayIP: GatewayIP}))
	g.log("Associato: %s.", peer.Name)
	g.onPair(PairEvent{Mac: p.mac, Paired: true, Message: "Associato: " + peer.Name})
}

// addPeer needs g.mu.
func (g *Gateway) addPeer(key keys.Key, name string) (Peer, error) {
	name = discovery.CleanName(name, "Mac")
	peers := slices.Clone(g.state.Peers)
	i := slices.IndexFunc(peers, func(p Peer) bool { return p.Key == key })
	if i >= 0 {
		peers[i].Name = name
	} else {
		ip := GatewayIP.Next()
		for slices.ContainsFunc(peers, func(p Peer) bool { return p.IP == ip }) {
			ip = ip.Next()
		}
		if !TunnelNet.Contains(ip.Next()) { // the last address is the broadcast
			return Peer{}, errors.New("troppi Mac associati")
		}
		peers = append(peers, Peer{name, key, ip, time.Now().UTC().Truncate(time.Second)})
		i = len(peers) - 1
	}
	next := g.state
	next.Peers = peers
	if err := state.Save(g.path, next); err != nil {
		return Peer{}, err
	}
	if err := g.dev.IpcSet(peerConfig(peers[i])); err != nil {
		return Peer{}, err
	}
	g.state = next
	return peers[i], nil
}

// Revoke removes a Mac by its key. Its tunnel stops at once.
func (g *Gateway) Revoke(key keys.Key) error {
	g.mu.Lock()
	next := g.state
	next.Peers = slices.DeleteFunc(slices.Clone(g.state.Peers), func(p Peer) bool { return p.Key == key })
	// Stop access first, even if saving fails.
	err := g.dev.IpcSet("public_key=" + key.Hex() + "\nremove=true\n")
	g.state = next
	if serr := state.Save(g.path, next); err == nil {
		err = serr
	}
	g.mu.Unlock()
	g.link.SetAllowed(g.peerKeys())
	return err
}
