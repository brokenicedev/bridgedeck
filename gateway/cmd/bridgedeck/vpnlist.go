package main

import (
	"fmt"

	"bridgedeck/gateway/internal/gateway"
)

// vpnRow is a line of "VPN su questo PC".
type vpnRow struct {
	ID        string `json:"id"`     // connection, empty when not connected
	Client    string `json:"client"` // program
	Saved     string `json:"saved"`  // ID, empty when not saved
	Name      string `json:"name"`
	Detail    string `json:"detail"`
	Connected bool   `json:"connected"`
	InUse     bool   `json:"inUse"`
	CanOpen   bool   `json:"canOpen"`
}

// vpnRows joins the installed programs (by client ID), the connected VPNs and the saved ones.
func vpnRows(installed map[string]string, on []gateway.VPN, saved []gateway.Saved, inUse string) (rows []vpnRow) {
	add := func(c gateway.Client) {
		start, connected := len(rows), map[string]bool{}
		n := 0
		for _, v := range on {
			if v.ClientID == c.ID {
				n++
			}
		}
		for _, v := range on {
			if v.ClientID != c.ID {
				continue
			}
			r := vpnRow{ID: v.ID, Client: c.ID, Name: c.Name, Connected: true, InUse: v.ID == inUse, CanOpen: installed[c.ID] != "", Detail: "Connessa"}
			if v.SavedID != "" {
				connected[v.SavedID] = true
				r.Saved, r.Name, r.Detail = v.SavedID, v.SavedName, c.Name+", connessa"
			} else if n > 1 || c.ID == gateway.WindowsVPN || c.ID == "wireguard" {
				r.Name += " · " + v.Name
			}
			switch {
			case len(v.Networks) == 1:
				r.Detail += ", 1 rete"
			case len(v.Networks) > 1:
				r.Detail += fmt.Sprintf(", %d reti", len(v.Networks))
			default:
				r.Detail += ", ma non dice quali reti ha"
			}
			if v.SavedID == "" && v.Domain != "" {
				r.Detail += ", " + v.Domain
			}
			rows = append(rows, r)
		}
		for _, s := range saved {
			if s.Client == c.ID && !connected[s.ID] {
				rows = append(rows, vpnRow{Client: c.ID, Saved: s.ID, Name: s.Name, Detail: c.Name + ", non connessa", CanOpen: installed[c.ID] != ""})
			}
		}
		if len(rows) == start && installed[c.ID] != "" {
			rows = append(rows, vpnRow{Client: c.ID, Name: c.Name, Detail: "Non connessa", CanOpen: true})
		}
	}
	for _, c := range gateway.Clients {
		add(c)
	}
	add(gateway.Client{ID: "custom", Name: "VPN"})
	return
}

// hostRow is a line of "Nomi dei server".
type hostRow struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Detail string `json:"detail"`
	Text   string `json:"text"`
	On     bool   `json:"on"`
}

func hostRows(lists []gateway.HostList, v gateway.VPN) (rows []hostRow) {
	used := map[string]string{} // name: list that has it
	for _, l := range lists {
		hosts, _ := gateway.ParseHosts(l.Text)
		r := hostRow{ID: l.ID, Name: l.Name, Text: l.Text, On: l.On, Detail: plural(len(hosts), "nome", "nomi")}
		if l.On {
			unreachable, taken, by := 0, 0, ""
			for _, h := range hosts {
				if first, ok := used[h.Name]; ok {
					taken++
					by = first
					continue
				}
				used[h.Name] = l.Name
				if !v.Allows(h.IP) {
					unreachable++
				}
			}
			if v.Connected && unreachable > 0 {
				r.Detail += fmt.Sprintf(", %d fuori dalle reti della VPN in uso", unreachable)
			}
			if taken > 0 {
				r.Detail += fmt.Sprintf(", %d già in %s, che vince", taken, by)
			}
		}
		rows = append(rows, r)
	}
	return
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
