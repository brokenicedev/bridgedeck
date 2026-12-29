package main

import (
	"bufio"
	"context"
	"encoding/json"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"bridgedeck/gateway/internal/bridge"
	"bridgedeck/gateway/internal/discovery"
	"bridgedeck/gateway/internal/gateway"
	"bridgedeck/gateway/internal/keys"
	"bridgedeck/gateway/internal/state"
)

// shareState is what the app shows while this Mac shares its VPN.
type shareState struct {
	Name     string           `json:"name"`
	Online   bool             `json:"online"`
	VPN      string           `json:"vpn"`  // in use; empty: none
	Full     bool             `json:"full"` // it does not tell its networks
	Choose   bool             `json:"choose"`
	Networks []string         `json:"networks"`
	VPNs     []bridge.VPNRow  `json:"vpns"`
	Hosts    []bridge.HostRow `json:"hosts"`
	Macs     []shareMac       `json:"macs"`
}

type shareMac struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	Online bool   `json:"online"`
}

// shareEvent is a line of the output of "condividi".
type shareEvent struct {
	Event   string      `json:"event"` // state, code, log, problem, error
	Message string      `json:"message,omitempty"`
	State   *shareState `json:"state,omitempty"`
	Mac     string      `json:"mac,omitempty"`
	Code    string      `json:"code,omitempty"` // empty: the pairing ended
	Paired  bool        `json:"paired,omitempty"`
	Expires int64       `json:"expires,omitempty"`
}

// shareCommand is a line of its input.
type shareCommand struct {
	Do    string `json:"do"`
	ID    string `json:"id"`
	Saved string `json:"saved"`
	Name  string `json:"name"`
	Text  string `json:"text"`
}

type logEvents struct{}

func (logEvents) Write(b []byte) (int, error) {
	say(shareEvent{Event: "log", Message: strings.TrimSpace(string(b))})
	return len(b), nil
}

func say(e shareEvent) {
	emitMu.Lock()
	defer emitMu.Unlock()
	json.NewEncoder(os.Stdout).Encode(e)
}

// share runs until its input closes: closing the app always ends the sharing.
// Unless remember is set, the Macs of the last time must pair again.
func share(ctx context.Context, path, name, testNets string, port int, remember bool) {
	log.SetFlags(0)
	log.SetOutput(logEvents{})
	quit := func(err error) {
		say(shareEvent{Event: "error", Message: err.Error()})
		os.Exit(1)
	}
	if port == 0 {
		port = discovery.DefaultPort
	}
	if !remember {
		var st gateway.State
		if err := state.Load(path, &st); err != nil {
			quit(err)
		}
		if len(st.Peers) > 0 {
			st.Peers = nil
			if err := state.Save(path, st); err != nil {
				quit(err)
			}
		}
	}
	b, err := bridge.Start(bridge.Options{Path: path, Port: port, Name: name, Platform: "mac", TestNets: testNets, OnPair: func(e gateway.PairEvent) {
		say(shareEvent{Event: "code", Mac: e.Mac, Code: e.Code, Message: e.Message, Paired: e.Paired, Expires: e.Expires.Unix()})
	}})
	if err != nil {
		quit(err)
	}
	apps := installedVPNs()
	changed := make(chan struct{}, 1)
	go func() {
		in := bufio.NewScanner(os.Stdin)
		in.Buffer(nil, 1<<20)
		for in.Scan() {
			var c shareCommand
			if json.Unmarshal(in.Bytes(), &c) != nil {
				continue
			}
			if err := obey(b, apps, c); err != nil {
				say(shareEvent{Event: "problem", Message: err.Error()})
			} else if strings.HasSuffix(c.Do, "-save") {
				say(shareEvent{Event: "saved"})
			}
			select {
			case changed <- struct{}{}:
			default:
			}
		}
		b.Stop()
	}()
	var last *shareState
	for {
		if now := takeShare(b, apps); !reflect.DeepEqual(now, last) {
			say(shareEvent{Event: "state", State: now})
			last = now
		}
		select {
		case <-ctx.Done():
			b.Stop()
			<-b.Done
			return
		case <-b.Done:
			if b.Err != nil {
				quit(b.Err)
			}
			return
		case <-changed:
		case <-time.After(time.Second):
		}
	}
}

func takeShare(b *bridge.Bridge, apps map[string]string) *shareState {
	v, on, online := b.GW.VPN(), b.GW.VPNs(), b.GW.Connected()
	s := &shareState{Name: b.Name, Online: b.GW.Online(), Networks: []string{}, Macs: []shareMac{},
		VPNs: bridge.VPNRows(apps, on, b.GW.Saved(), v.ID), Hosts: bridge.HostRows(b.GW.HostLists(), v)}
	if v.Connected {
		if s.VPN = v.SavedName; s.VPN == "" {
			s.VPN = v.Client
		}
		s.Full = len(v.Networks) == 0
	}
	s.Choose = !v.Connected && len(on) > 0
	for _, n := range v.Networks {
		s.Networks = append(s.Networks, n.String())
	}
	for _, p := range b.GW.Peers() {
		s.Macs = append(s.Macs, shareMac{p.Key.Hex(), p.Name, online[p.Key]})
	}
	return s
}

func obey(b *bridge.Bridge, apps map[string]string, c shareCommand) error {
	switch c.Do {
	case "vpn-open":
		if apps[c.ID] == "" {
			return nil
		}
		return exec.Command("/usr/bin/open", apps[c.ID]).Run()
	case "vpn-use":
		return b.GW.UseVPN(c.ID)
	case "vpn-save":
		return b.GW.SaveVPN(c.ID, c.Saved, c.Name)
	case "vpn-delete":
		return b.GW.DeleteVPN(c.Saved)
	case "hosts-save":
		return b.GW.SaveHosts(c.ID, c.Name, c.Text)
	case "hosts-on", "hosts-off":
		return b.GW.UseHosts(c.ID, c.Do == "hosts-on")
	case "hosts-delete":
		return b.GW.DeleteHosts(c.ID)
	case "revoke":
		key, err := keys.ParseHex(c.ID)
		if err != nil {
			return err
		}
		return b.GW.Revoke(key)
	}
	return nil
}

// installedVPNs finds the VPN apps, by client ID.
func installedVPNs() map[string]string {
	out, best := map[string]string{}, map[string]int{}
	home, _ := os.UserHomeDir()
	for _, folder := range []string{"/Applications", filepath.Join(home, "Applications")} {
		for _, pattern := range []string{"*.app", "*/*.app"} { // some have a folder of their own
			list, _ := filepath.Glob(filepath.Join(folder, pattern))
			for _, path := range list {
				if strings.Contains(strings.TrimSuffix(path, ".app"), ".app/") {
					continue
				}
				if id, rank, ok := gateway.ClientOfShortcut(strings.TrimSuffix(filepath.Base(path), ".app")); ok && (out[id] == "" || rank < best[id]) {
					out[id], best[id] = path, rank
				}
			}
		}
	}
	return out
}
