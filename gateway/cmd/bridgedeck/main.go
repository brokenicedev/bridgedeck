// Command bridgedeck is the gateway for the Windows PC running FortiClient.
// It needs no configuration: it announces itself on the local network, and a
// Mac that asks to pair makes it show a one-time code. On Windows it has a small
// window and an icon near the clock; elsewhere, for tests, it uses the terminal.
package main

import (
	"context"
	"crypto/rand"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync/atomic"

	"bridgedeck/gateway/internal/discovery"
	"bridgedeck/gateway/internal/gateway"
	"bridgedeck/gateway/internal/keys"
	"bridgedeck/gateway/internal/relay"
	"bridgedeck/gateway/internal/state"
)

const defaultPort = 47600

type options struct {
	path     string
	port     int
	adapter  string
	testNets string
	hidden   bool
}

func parseOptions() (o options) {
	flag.StringVar(&o.path, "state", state.DefaultPath("gateway.json"), "file di configurazione")
	flag.IntVar(&o.port, "port", defaultPort, "porta a cui si collegano i Mac")
	flag.StringVar(&o.adapter, "adapter", "", "testo da cercare nella descrizione della scheda VPN (predefinito: fortinet)")
	flag.StringVar(&o.testNets, "test-networks", "", "solo per prove senza VPN: reti separate da virgola")
	flag.BoolVar(&o.hidden, "avvio", false, "parte senza aprire la finestra")
	flag.Parse()
	return
}

// bridge is everything except the window.
type bridge struct {
	name string
	port int
	gw   *gateway.Gateway
	// firewall is false when Windows may be blocking the Macs.
	firewall atomic.Bool
	stop     context.CancelFunc
	done     chan struct{} // closed when the bridge ends
	err      error         // valid after done
}

func startBridge(o options, onPair func(gateway.PairEvent)) (*bridge, error) {
	st := gateway.State{Adapter: "fortinet"}
	if err := state.Load(o.path, &st); err != nil {
		return nil, err
	}
	if st.PrivateKey.IsZero() {
		st.PrivateKey = keys.NewPrivate()
	}
	if o.adapter != "" {
		st.Adapter = o.adapter
	}
	if err := state.Save(o.path, st); err != nil {
		return nil, err
	}
	detector := gateway.FortiClient(st.Adapter)
	if o.testNets != "" {
		var nets []netip.Prefix
		for _, s := range strings.Split(o.testNets, ",") {
			p, err := netip.ParsePrefix(strings.TrimSpace(s))
			if err != nil {
				return nil, err
			}
			nets = append(nets, p.Masked())
		}
		detector = gateway.Static(nets, nil, "")
	}

	l, err := net.Listen("tcp", fmt.Sprintf(":%d", o.port))
	if err != nil {
		return nil, fmt.Errorf("BridgeDeck è già aperto in un'altra finestra, oppure la porta %d è occupata.\n\n%v", o.port, err)
	}
	// The meeting point for the Macs runs inside this program. Only this process
	// knows the token, so nobody else can act as the gateway.
	token := rand.Text()
	go http.Serve(l, localOnly(relay.New(token, func(string, ...any) {})))

	name, _ := os.Hostname()
	name, _, _ = strings.Cut(name, ".")
	b := &bridge{name: discovery.CleanName(name, "PC"), port: o.port, done: make(chan struct{})}
	b.firewall.Store(true)
	b.gw, err = gateway.New(gateway.Options{Name: b.name, Path: o.path, State: st, Detector: detector, Log: log.Printf, OnPair: onPair,
		RelayURL: fmt.Sprintf("ws://127.0.0.1:%d/relay", o.port), Token: token})
	if err != nil {
		return nil, err
	}
	ctx, stop := context.WithCancel(context.Background())
	b.stop = stop
	go func() {
		err := discovery.Announce(ctx, discovery.Beacon{Name: b.name, Key: st.PrivateKey.Public(), Port: o.port}, func(i net.Interface) bool {
			return hasAddress(i, b.gw.VPN().LocalIP) // never on the customer's network
		})
		if err != nil {
			log.Print("Non riesco ad annunciarmi sulla rete: ", err)
		}
	}()
	go b.allowFirewall()
	go func() {
		b.err = b.gw.Run(ctx)
		if b.err != nil {
			log.Print("Il ponte si è fermato: ", b.err)
		}
		close(b.done)
	}()
	log.Printf("Pronto. Sul Mac apri BridgeDeck, premi Associa e scegli \"%s\".", b.name)
	return b, nil
}

func (b *bridge) allowFirewall() {
	err := openFirewall(b.port)
	b.firewall.Store(err == nil)
	if err != nil {
		log.Print("Attenzione: ", err, ".")
	}
}

// localOnly refuses connections from outside the local network.
func localOnly(next http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/relay", next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		from, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil || !discovery.Local(from.Addr()) {
			http.Error(w, "local network only", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func hasAddress(i net.Interface, ip netip.Addr) bool {
	addrs, _ := i.Addrs()
	return ip.IsValid() && slices.ContainsFunc(addrs, func(a net.Addr) bool {
		p, err := netip.ParsePrefix(a.String())
		return err == nil && p.Addr().Unmap() == ip
	})
}
