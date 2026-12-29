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
	"bridgedeck/gateway/internal/version"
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
	Outdated  bool           `json:"outdated,omitempty"` // the PC runs an older bridgedeck.exe
	Names     []string       `json:"names,omitempty"`
	Client    string         `json:"client,omitempty"` // VPN program on the PC
	Domain    string         `json:"domain,omitempty"`
	Networks  []netip.Prefix `json:"networks,omitempty"`
	Ask       []netip.Prefix `json:"ask,omitempty"` // public networks waiting for consent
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
	address := flag.String("address", "", "indirizzo o nome del PC, se non compare da solo")
	port := flag.Int("porta", 0, "condividi: porta a cui si collegano i Mac")
	remember := flag.Bool("ricorda", false, "condividi: i Mac associati l'ultima volta restano associati")
	testNets := flag.String("test-networks", "", "condividi: reti fisse al posto della VPN, solo per prove")
	approve := flag.String("consenti", "", "connetti: reti pubbliche da accettare, separate da virgola")
	helper := flag.Bool("aiutante", false, "la scheda di rete la crea l'aiutante dell'app; la password solo se non risponde")
	tunPrompt := flag.String("tun", "", "crea la scheda di rete per tutti i programmi; il testo spiega la richiesta della password")
	flag.BoolVar(&jsonMode, "json", false, "eventi JSON, per l'app")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "Uso:\n  bridgeclient cerca              elenca i PC sulla rete\n  bridgeclient trova INDIRIZZO    chiede chi è il PC a quell'indirizzo\n  bridgeclient chiedi CHIAVE      fa mostrare un codice al PC\n  bridgeclient associa CHIAVE CODICE\n  bridgeclient connetti\n  bridgeclient condividi [NOME]    condivide la VPN di questo Mac\nOpzioni, prima del comando:")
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

	if flag.Arg(0) == "condividi" && flag.NArg() <= 2 {
		share(ctx, *path, flag.Arg(1), *testNets, *port, *remember)
		return
	}

	var st client.State
	must(state.Load(*path, &st))
	pcs := client.NewLocator(*address, st.Address, st.Name)
	go func() {
		if err := discovery.Listen(ctx, pcs.Add); err != nil {
			emit(event{Event: "log", Message: err.Error()}, err.Error())
		}
	}()
	name, _ := os.Hostname()
	name, _, _ = strings.Cut(name, ".")
	switch {
	case flag.Arg(0) == "cerca" && flag.NArg() == 1:
		search(ctx, pcs)
	case flag.Arg(0) == "trova" && flag.NArg() == 2:
		b, err := client.Identify(ctx, flag.Arg(1))
		must(err)
		emit(event{Event: "found", PCs: []pc{{b.Name, b.Key.Hex()}}}, "  "+b.Name+"  "+b.Key.Hex())
	case flag.Arg(0) == "chiedi" && flag.NArg() == 2:
		gateway, err := keys.ParseHex(flag.Arg(1))
		must(err)
		if st.PrivateKey.IsZero() {
			st.PrivateKey = keys.NewPrivate()
			must(state.Save(*path, st)) // the code is valid only for this key
		}
		must(client.Ask(ctx, pcs.URLs(gateway), st.PrivateKey, gateway, name))
		emit(event{Event: "asked"}, "Il PC mostra il codice. Ora esegui: bridgeclient associa CHIAVE CODICE")
	case flag.Arg(0) == "associa" && flag.NArg() == 3:
		gateway, err := keys.ParseHex(flag.Arg(1))
		must(err)
		if st.PrivateKey.IsZero() {
			fail("Prima esegui: bridgeclient chiedi CHIAVE")
		}
		next, err := client.Pair(ctx, pcs.URLs(gateway), st.PrivateKey, gateway, name, flag.Arg(2))
		must(err)
		must(state.Save(*path, next))
		emit(event{Event: "paired", Gateway: next.Name}, "Associato a "+next.Name+". Ora esegui: bridgeclient connetti")
	case flag.Arg(0) == "connetti" && flag.NArg() == 1:
		if st.Gateway.IsZero() {
			fail("Prima associa questo Mac")
		}
		for _, n := range strings.FieldsFunc(*approve, func(r rune) bool { return r == ',' }) {
			p, err := netip.ParsePrefix(n)
			must(err)
			if !slices.Contains(st.Approved, p) {
				st.Approved = append(st.Approved, p)
			}
		}
		if *approve != "" {
			must(state.Save(*path, st))
		}
		connect(ctx, *path, *socks, *tunPrompt, *helper, st, pcs)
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

// search reports the list of PCs whenever it changes.
func search(ctx context.Context, f *client.Locator) {
	last := "-"
	for ctx.Err() == nil {
		pcs := []pc{}
		text := "PC trovati:"
		for _, s := range f.Announced() {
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

func connect(ctx context.Context, path, socks, tunPrompt string, helper bool, st client.State, pcs *client.Locator) {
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
	c, err := client.New(ctx, pcs.URLs(st.Gateway), st, client.Events{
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
		e := event{Event: "status", Gateway: next.Name, Domain: next.Domain, Networks: next.Networks, Ask: c.Ask(), Names: next.Names, Conflicts: client.Conflicts(next.Networks)}
		text := "PC non raggiungibile"
		if err == nil {
			e.Outdated = s.Platform == "" && s.Version < version.Exe()
			e.Reachable, e.VPN, e.Client = true, s.VPN.Connected, s.VPN.Client
			text = fmt.Sprintf("collegato a %s, ma la VPN del cliente è disconnessa", s.Name)
			if e.VPN {
				text = fmt.Sprintf("collegato a %s, VPN attiva, %d reti", s.Name, len(e.Networks))
			}
		}
		// Ask for the password only when there is something to reach.
		if tunPrompt != "" && cardDone == nil && e.Reachable && len(next.Networks) > 0 {
			cardDone = make(chan struct{})
			go func() { defer close(cardDone); serveCard(ctx, c, tunPrompt, helper, pcs) }()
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
func serveCard(ctx context.Context, c *client.Client, prompt string, helper bool, pcs *client.Locator) {
	off := func(err error) {
		if ctx.Err() == nil {
			emit(event{Event: "tun", Message: err.Error()}, "scheda di rete non attiva: "+err.Error())
		}
	}
	st := c.State()
	var ask func(string)
	if helper {
		ask = func(socket string) { emit(event{Event: "helper", Message: socket}, "chiedo la scheda di rete all'app") }
	}
	card, err := netcard.Open(ctx, prompt, ask, st.TunnelIP, st.GatewayIP)
	if err != nil {
		off(err)
		return
	}
	defer card.Close()
	c.Attach(card.File)
	defer c.Attach(nil)
	last := "-"
	for ctx.Err() == nil {
		st := c.State()
		// Without the PC's address the tunnel could swallow its own connection.
		if known := pcs.Addresses(st.Gateway); len(known) > 0 {
			keep := append(known, netcard.Infrastructure()...)
			plan := client.PlanRoutes(st.Networks, st.Domain, netcard.OtherRoutes(card.Name), keep)
			plan.Names = client.AskNames(st.Names)
			gone, err := card.Set(plan)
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
