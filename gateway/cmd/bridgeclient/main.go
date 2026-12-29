// Command bridgeclient is the Mac side of BridgeDeck. The app runs it with
// -json; it also works alone from the terminal. Programs use it as a SOCKS5 proxy,
// so it needs no administrator rights. With -tun every program reaches the
// customer, through a network interface created by a small administrator helper.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"bridgedeck/gateway/internal/client"
	"bridgedeck/gateway/internal/discovery"
	"bridgedeck/gateway/internal/keys"
	"bridgedeck/gateway/internal/netcard"
	"bridgedeck/gateway/internal/state"
)

// event is one line of the -json output.
type event struct {
	Event     string         `json:"event"` // found, asked, paired, relay, peer_gone, proxy, tun, status, log, error
	Connected bool           `json:"connected,omitempty"`
	Message   string         `json:"message,omitempty"`
	Gateway   string         `json:"gateway,omitempty"`
	Address   string         `json:"address,omitempty"`
	Reachable bool           `json:"reachable,omitempty"`
	VPN       bool           `json:"vpn,omitempty"`
	Domain    string         `json:"domain,omitempty"`
	Networks  []netip.Prefix `json:"networks,omitempty"`
	Conflicts []netip.Prefix `json:"conflicts,omitempty"`
	PCs       []pc           `json:"pcs,omitempty"`
}

// pc is a gateway announced on the local network.
type pc struct {
	Name string `json:"name"`
	Key  string `json:"key"` // hexadecimal
}

var (
	jsonMode bool
	emitMu   sync.Mutex
)

// emit prints an event as JSON for the app, or as text for a person.
func emit(e event, text string) {
	emitMu.Lock()
	defer emitMu.Unlock()
	if jsonMode {
		json.NewEncoder(os.Stdout).Encode(e)
	} else if text != "" {
		log.Print(text)
	}
}

func main() {
	path := flag.String("state", state.DefaultPath("client.json"), "file di configurazione")
	socks := flag.String("socks", "127.0.0.1:1080", "indirizzo locale del proxy SOCKS5; vuoto: nessun proxy")
	tunPrompt := flag.String("tun", "", "crea la scheda di rete per tutti i programmi; il testo spiega la richiesta della password")
	flag.BoolVar(&jsonMode, "json", false, "eventi JSON, per l'app")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "Uso:\n  bridgeclient cerca              elenca i PC sulla rete\n  bridgeclient chiedi CHIAVE      fa mostrare un codice al PC\n  bridgeclient associa CHIAVE CODICE\n  bridgeclient connetti\nOpzioni, prima del comando:")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.Arg(0) == netcard.Command && flag.NArg() == 2 {
		if err := netcard.Serve(flag.Arg(1)); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	log.SetFlags(log.Ltime)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if jsonMode {
		go stopWithParent(stop)
	}

	var st client.State
	must(state.Load(*path, &st))
	pcs := newFinder()
	go func() {
		if err := discovery.Listen(ctx, pcs.add); err != nil {
			emit(event{Event: "log", Message: err.Error()}, err.Error())
		}
	}()
	name, _ := os.Hostname()
	name, _, _ = strings.Cut(name, ".")
	switch {
	case flag.Arg(0) == "cerca" && flag.NArg() == 1:
		search(ctx, pcs)
	case flag.Arg(0) == "chiedi" && flag.NArg() == 2:
		gateway, err := keys.ParseHex(flag.Arg(1))
		must(err)
		if st.PrivateKey.IsZero() {
			st.PrivateKey = keys.NewPrivate()
			must(state.Save(*path, st)) // the code is valid only for this key
		}
		must(client.Ask(ctx, pcs.urls(gateway), st.PrivateKey, gateway, name))
		emit(event{Event: "asked"}, "Il PC mostra il codice. Ora esegui: bridgeclient associa CHIAVE CODICE")
	case flag.Arg(0) == "associa" && flag.NArg() == 3:
		gateway, err := keys.ParseHex(flag.Arg(1))
		must(err)
		if st.PrivateKey.IsZero() {
			fail("Prima esegui: bridgeclient chiedi CHIAVE")
		}
		next, err := client.Pair(ctx, pcs.urls(gateway), st.PrivateKey, gateway, name, flag.Arg(2))
		must(err)
		must(state.Save(*path, next))
		emit(event{Event: "paired", Gateway: next.Name}, "Associato a "+next.Name+". Ora esegui: bridgeclient connetti")
	case flag.Arg(0) == "connetti" && flag.NArg() == 1:
		if st.Gateway.IsZero() {
			fail("Prima associa questo Mac")
		}
		connect(ctx, *path, *socks, *tunPrompt, st, pcs.urls(st.Gateway))
	default:
		flag.Usage()
		os.Exit(2)
	}
}

// stopWithParent ends the tunnel if the app crashes.
func stopWithParent(stop func()) {
	parent := os.Getppid()
	for os.Getppid() == parent {
		time.Sleep(time.Second)
	}
	stop()
}

// finder remembers the gateways announced on the local network.
type finder struct {
	mu   sync.Mutex
	seen map[string]sighting // by address
}

type sighting struct {
	discovery.Found
	at time.Time
}

func newFinder() *finder { return &finder{seen: map[string]sighting{}} }

func (f *finder) add(found discovery.Found) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen[found.URL] = sighting{found, time.Now()}
	for u, s := range f.seen {
		if time.Since(s.at) > 5*discovery.Interval {
			delete(f.seen, u)
		}
	}
}

func (f *finder) recent() (out []sighting) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.seen {
		if time.Since(s.at) <= 5*discovery.Interval {
			out = append(out, s)
		}
	}
	return
}

// urls returns the current addresses of a gateway, IPv6 first because VPNs do not redirect it.
func (f *finder) urls(gateway keys.Key) func() []string {
	return func() (out []string) {
		found := f.recent()
		slices.SortFunc(found, func(a, b sighting) int {
			if a.IPv6 != b.IPv6 {
				if a.IPv6 {
					return -1
				}
				return 1
			}
			return strings.Compare(a.URL, b.URL)
		})
		for _, s := range found {
			if s.Key == gateway {
				out = append(out, s.URL)
			}
		}
		return
	}
}

// search reports the list of PCs whenever it changes.
func search(ctx context.Context, f *finder) {
	last := "-"
	for ctx.Err() == nil {
		pcs := []pc{}
		text := "PC trovati:"
		for _, s := range f.recent() {
			p := pc{s.Name, s.Key.Hex()}
			if !slices.Contains(pcs, p) {
				pcs = append(pcs, p)
			}
		}
		slices.SortFunc(pcs, func(a, b pc) int { return strings.Compare(a.Name+a.Key, b.Name+b.Key) })
		for _, p := range pcs {
			text += "\n  " + p.Name + "  " + p.Key
		}
		if now := fmt.Sprint(pcs); now != last {
			emit(event{Event: "found", PCs: pcs}, text)
			last = now
		}
		select {
		case <-ctx.Done():
		case <-time.After(300 * time.Millisecond):
		}
	}
}

func connect(ctx context.Context, path, socks, tunPrompt string, st client.State, urls func() []string) {
	var l net.Listener
	if socks != "" {
		host, _, err := net.SplitHostPort(socks)
		must(err)
		if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
			fail("Il proxy non ha password: usa un indirizzo locale, come 127.0.0.1:1080")
		}
		l, err = net.Listen("tcp", socks)
		must(err)
	}
	c, err := client.New(ctx, urls, st, client.Events{
		Relay: func(up bool, err error) {
			if up {
				emit(event{Event: "relay", Connected: true}, "collegato al PC")
				return
			}
			emit(event{Event: "relay", Message: fmt.Sprint(err)}, fmt.Sprintf("PC non collegato (%v), riprovo", err))
		},
		PeerGone: func() { emit(event{Event: "peer_gone"}, "questo Mac non è più associato al PC") },
		Log: func(f string, a ...any) {
			m := fmt.Sprintf(f, a...)
			emit(event{Event: "log", Message: m}, m)
		},
	})
	must(err)
	if l != nil {
		go c.ServeSOCKS(l)
		emit(event{Event: "proxy", Address: l.Addr().String()}, "proxy SOCKS5 su "+l.Addr().String())
	}

	last, saved := "", fmt.Sprint(st)
	var cardDone chan struct{}
	defer func() {
		if cardDone != nil {
			<-cardDone
		}
	}()
	for ctx.Err() == nil {
		s, next, err := c.Refresh(ctx)
		if ctx.Err() != nil {
			return
		}
		e := event{Event: "status", Gateway: next.Name, Domain: next.Domain, Networks: next.Networks, Conflicts: client.Conflicts(next.Networks)}
		text := "PC non raggiungibile"
		if err == nil {
			e.Reachable, e.VPN = true, s.VPN.Connected
			text = fmt.Sprintf("collegato a %s, ma FortiClient è disconnesso", s.Name)
			if e.VPN {
				text = fmt.Sprintf("collegato a %s, VPN attiva, %d reti", s.Name, len(e.Networks))
			}
		}
		// Ask for the password only when there is something to reach.
		if tunPrompt != "" && cardDone == nil && e.Reachable && len(next.Networks) > 0 {
			cardDone = make(chan struct{})
			go func() { defer close(cardDone); serveCard(ctx, c, tunPrompt, urls) }()
		}
		if key := fmt.Sprint(e); key != last {
			emit(e, text)
			last = key
		}
		if now := fmt.Sprint(next); now != saved {
			if err := state.Save(path, next); err != nil {
				emit(event{Event: "log", Message: err.Error()}, "configurazione non salvata: "+err.Error())
			} else {
				saved = now
			}
		}
		wait := 5 * time.Second
		if err != nil {
			wait = 2 * time.Second
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
}

// serveCard lets every program reach the customer, until ctx ends.
func serveCard(ctx context.Context, c *client.Client, prompt string, urls func() []string) {
	off := func(err error) {
		if ctx.Err() == nil {
			emit(event{Event: "tun", Message: err.Error()}, "scheda di rete non attiva: "+err.Error())
		}
	}
	st := c.State()
	card, err := netcard.Open(ctx, prompt, st.TunnelIP, st.GatewayIP)
	if err != nil {
		off(err)
		return
	}
	defer card.Close()
	c.Attach(card.File)
	defer c.Attach(nil)
	var pcs []netip.Addr // every address of the PC seen so far
	last := "-"
	for ctx.Err() == nil {
		for _, u := range urls() {
			if p, err := url.Parse(u); err == nil {
				if ip, err := netip.ParseAddr(p.Hostname()); err == nil && ip.Is4() && !slices.Contains(pcs, ip) {
					pcs = append(pcs, ip)
				}
			}
		}
		st := c.State()
		// Without the PC's address the tunnel could swallow its own connection.
		if len(pcs) > 0 {
			keep := append(slices.Clone(pcs), netcard.Infrastructure()...)
			gone, err := card.Set(client.PlanRoutes(st.Networks, st.Domain, netcard.LocalNets(card.Name), keep))
			if gone {
				off(err)
				return
			}
			if now := fmt.Sprint(err); now != last {
				if last = now; err != nil {
					emit(event{Event: "tun", Connected: true, Message: err.Error()}, "scheda di rete, rotte incomplete: "+err.Error())
				} else {
					emit(event{Event: "tun", Connected: true}, "scheda di rete attiva: tutti i programmi raggiungono il cliente")
				}
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	}
}

func must(err error) {
	if err != nil {
		fail(err.Error())
	}
}

func fail(message string) {
	emit(event{Event: "error", Message: message}, "Errore: "+message)
	os.Exit(1)
}
