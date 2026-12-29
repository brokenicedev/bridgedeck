// Package bridge runs a gateway on this computer: the meeting point for the Macs,
// the announcements on the local network and the tunnel.
package bridge

import (
	"context"
	"crypto/rand"
	"encoding/json"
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

// Bridge is a running gateway.
type Bridge struct {
	Name string
	Port int
	GW   *gateway.Gateway
	// Firewall is false when the system may be blocking the Macs.
	Firewall     atomic.Bool
	openFirewall func(port int) error
	Stop         context.CancelFunc
	Done         chan struct{} // closed when the bridge ends
	Err          error         // valid after Done
}

// Options says how to start a bridge.
type Options struct {
	Path         string // state file
	Port         int
	Name         string // of this computer; empty: the system's
	Platform     string // sent to the Macs; empty for Windows
	Adapter      string // see gateway.Detect
	TestNets     string // fixed networks instead of a VPN, for tests
	OnPair       func(gateway.PairEvent)
	OpenFirewall func(port int) error
}

// Start opens the port, announces this computer and serves the Macs.
func Start(o Options) (*Bridge, error) {
	var st gateway.State
	if err := state.Load(o.Path, &st); err != nil {
		return nil, err
	}
	if st.PrivateKey.IsZero() {
		st.PrivateKey = keys.NewPrivate()
	}
	if o.Adapter != "" {
		st.Adapter = o.Adapter
	}
	if err := state.Save(o.Path, st); err != nil {
		return nil, err
	}
	detector := gateway.Detect(st.Adapter)
	if o.TestNets != "" {
		var nets []netip.Prefix
		for _, s := range strings.Split(o.TestNets, ",") {
			p, err := netip.ParsePrefix(strings.TrimSpace(s))
			if err != nil {
				return nil, err
			}
			nets = append(nets, p.Masked())
		}
		detector = gateway.Static(nets, nil, "")
	}

	l, err := net.Listen("tcp", fmt.Sprintf(":%d", o.Port))
	if err != nil {
		return nil, fmt.Errorf("BridgeDeck è già aperto in un'altra finestra, oppure la porta %d è occupata.\n\n%v", o.Port, err)
	}
	name := o.Name
	if name == "" {
		name, _ = os.Hostname()
		name, _, _ = strings.Cut(name, ".")
	}
	b := &Bridge{Name: discovery.CleanName(name, "PC"), Port: o.Port, openFirewall: o.OpenFirewall, Done: make(chan struct{})}
	b.Firewall.Store(true)
	beacon := discovery.Beacon{Version: 1, Name: b.Name, Key: st.PrivateKey.Public(), Port: o.Port}
	// The meeting point for the Macs runs inside this program. Only this process
	// knows the token, so nobody else can act as the gateway.
	token := rand.Text()
	b.GW, err = gateway.New(gateway.Options{Name: b.Name, Path: o.Path, State: st, Detector: detector, Log: log.Printf, OnPair: o.OnPair, Platform: o.Platform,
		RelayURL: fmt.Sprintf("ws://127.0.0.1:%d/relay", o.Port), Token: token})
	if err != nil {
		return nil, err
	}
	go http.Serve(l, localOnly(relay.New(token, func(string, ...any) {}), beacon, func() []netip.Addr { return b.GW.CustomerIPs() }))
	ctx, stop := context.WithCancel(context.Background())
	b.Stop = stop
	go func() {
		err := discovery.Announce(ctx, beacon, func(i net.Interface) bool {
			return hasAddress(i, b.GW.CustomerIPs()) // never on a customer's network
		})
		if err != nil {
			log.Print("Non riesco ad annunciarmi sulla rete: ", err)
		}
	}()
	go b.AllowFirewall()
	go func() {
		b.Err = b.GW.Run(ctx)
		if b.Err != nil {
			log.Print("Il ponte si è fermato: ", b.Err)
		}
		close(b.Done)
	}()
	log.Printf("Pronto. Sul Mac apri BridgeDeck, premi Associa e scegli \"%s\".", b.Name)
	return b, nil
}

// AllowFirewall asks the system to let the Macs in.
func (b *Bridge) AllowFirewall() {
	if b.openFirewall == nil {
		return
	}
	err := b.openFirewall(b.Port)
	b.Firewall.Store(err == nil)
	if err != nil {
		log.Print("Attenzione: ", err, ".")
	}
}

// localOnly refuses connections from outside the local network and the office VPN,
// and those that come from the customer's network.
func localOnly(next http.Handler, id discovery.Beacon, customer func() []netip.Addr) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/relay", next)
	mux.HandleFunc("GET "+discovery.IDPath, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(id) // the same data it announces
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		from, err := netip.ParseAddrPort(r.RemoteAddr)
		to, _ := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
		if err != nil || !discovery.Local(from.Addr()) || to == nil || slices.Contains(customer(), to.AddrPort().Addr().Unmap()) {
			http.Error(w, "local network only", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func hasAddress(i net.Interface, ips []netip.Addr) bool {
	addrs, _ := i.Addrs()
	return slices.ContainsFunc(addrs, func(a net.Addr) bool {
		p, err := netip.ParsePrefix(a.String())
		return err == nil && slices.Contains(ips, p.Addr().Unmap())
	})
}
