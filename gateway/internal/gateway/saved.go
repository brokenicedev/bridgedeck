package gateway

import (
	"crypto/rand"
	"errors"
	"net/netip"
	"slices"
	"strings"

	"bridgedeck/gateway/internal/state"
)

// Saved is a customer's VPN with a name of its own.
type Saved struct {
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	Client   string         `json:"client"` // program
	Networks []netip.Prefix `json:"networks"`
	Domain   string         `json:"domain"`
}

// recognize finds which saved VPN v is: the same program can connect to several
// customers, so what counts is the domain and the networks.
func recognize(saved []Saved, v VPN) *Saved {
	var best *Saved
	top := 0.0
	for i := range saved {
		s := &saved[i]
		if s.Client != v.ClientID || s.Domain != "" && v.Domain != "" && !strings.EqualFold(s.Domain, v.Domain) {
			continue
		}
		common := 0
		for _, n := range s.Networks {
			if slices.Contains(v.Networks, n) {
				common++
			}
		}
		score := 0.5 // neither tells its networks
		if all := len(s.Networks) + len(v.Networks) - common; all > 0 {
			score = float64(common) / float64(all)
		}
		if s.Domain != "" && strings.EqualFold(s.Domain, v.Domain) {
			score++
		}
		if score >= 0.5 && score > top {
			best, top = s, score
		}
	}
	return best
}

// name completes v with what was saved about it.
func (v *VPN) name(saved []Saved) {
	v.SavedID, v.SavedName = "", ""
	if s := recognize(saved, *v); s != nil {
		v.SavedID, v.SavedName = s.ID, s.Name
	}
}

func cleanName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" || len(name) > 60 {
		return "", errors.New("Scrivi un nome (al massimo 60 lettere).")
	}
	return name, nil
}

func (g *Gateway) Saved() []Saved {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return slices.Clone(g.state.Saved)
}

// SaveVPN names a connected VPN (by connection ID) or changes a saved one (by its ID).
func (g *Gateway) SaveVPN(connection, id, name string) error {
	name, err := cleanName(name)
	if err != nil {
		return err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	list := slices.Clone(g.state.Saved)
	if slices.ContainsFunc(list, func(s Saved) bool { return s.ID != id && strings.EqualFold(s.Name, name) }) {
		return errors.New("C'è già una VPN con questo nome.")
	}
	if id != "" {
		i := slices.IndexFunc(list, func(s Saved) bool { return s.ID == id })
		if i < 0 {
			return errors.New("Questa VPN non è più nell'elenco.")
		}
		list[i].Name = name
	} else {
		i := slices.IndexFunc(g.scan.VPNs, func(v VPN) bool { return v.ID == connection })
		if i < 0 {
			return errors.New("La VPN si è disconnessa: connettila di nuovo, poi salva.")
		}
		v := g.scan.VPNs[i]
		list = append(list, Saved{ID: rand.Text(), Name: name, Client: v.ClientID, Networks: v.Networks, Domain: v.Domain})
	}
	return g.setSaved(list)
}

func (g *Gateway) DeleteVPN(id string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.setSaved(slices.DeleteFunc(slices.Clone(g.state.Saved), func(s Saved) bool { return s.ID == id }))
}

// setSaved stores the list and uses it at once. g.mu must be held.
func (g *Gateway) setSaved(list []Saved) error {
	next := g.state
	next.Saved = list
	if err := state.Save(g.path, next); err != nil {
		return err
	}
	g.state = next
	scan := Scan{VPNs: slices.Clone(g.scan.VPNs), HostIPs: g.scan.HostIPs}
	g.applyVPN(scan, true, false)
	return nil
}
