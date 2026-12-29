package gateway

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"bridgedeck/gateway/internal/state"
)

// HostList is a small hosts file with a name. The person turns it on and off,
// whatever VPN is in use; every paired Mac follows the ones that are on.
type HostList struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Text string `json:"text"` // as typed
	On   bool   `json:"on"`
}

// Host is a name of a hosts file.
type Host struct {
	Name string
	IP   netip.Addr
}

// LocalSuffix completes host names without dots, which Macs cannot ask to a chosen DNS.
const LocalSuffix = "bridgedeck.internal"

// MaxHosts limits the names in use together.
const MaxHosts = 100

var hostRE = regexp.MustCompile(`^[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?(\.[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?)*$`)

// parseLine reads a line of a hosts file. An empty line has no hosts.
func parseLine(line string) (out []Host, err error) {
	line, _, _ = strings.Cut(line, "#")
	f := strings.Fields(line)
	if len(f) == 0 {
		return nil, nil
	}
	ip, err := netip.ParseAddr(f[0])
	if err != nil || !ip.Is4() || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() {
		return nil, fmt.Errorf("\"%s\" non è un indirizzo valido: scrivi prima l'indirizzo, poi il nome", f[0])
	}
	if len(f) == 1 {
		return nil, fmt.Errorf("manca il nome dopo %s", f[0])
	}
	for _, n := range f[1:] {
		n = strings.TrimSuffix(strings.ToLower(n), ".")
		if len(n) > 240 || !hostRE.MatchString(n) || n == "localhost" {
			return nil, fmt.Errorf("\"%s\" non è un nome valido", n)
		}
		out = append(out, Host{n, ip})
	}
	return out, nil
}

// ParseHosts reads the text of a hosts file. The first line with a name wins.
func ParseHosts(text string) (out []Host, err error) {
	i := 0
	for line := range strings.Lines(text) {
		i++
		hosts, err := parseLine(line)
		if err != nil {
			return nil, fmt.Errorf("Riga %d: %w", i, err)
		}
		for _, h := range hosts {
			if !slices.ContainsFunc(out, func(o Host) bool { return o.Name == h.Name }) {
				out = append(out, h)
			}
		}
	}
	if len(out) > MaxHosts {
		return nil, fmt.Errorf("Troppi nomi: al massimo %d", MaxHosts)
	}
	return out, nil
}

// ImportHosts keeps the useful lines of this PC's hosts file.
func ImportHosts(text string) string {
	var out []string
	n := 0
	for line := range strings.Lines(strings.TrimPrefix(text, "\ufeff")) {
		if hosts, err := parseLine(line); err == nil && len(hosts) > 0 && n+len(hosts) <= MaxHosts {
			n += len(hosts)
			out = append(out, strings.TrimSpace(line))
		}
	}
	return strings.Join(out, "\n")
}

// merge joins the lists that are on. The first one with a name wins.
func merge(lists []HostList) (out []Host) {
	for _, l := range lists {
		if !l.On {
			continue
		}
		hosts, _ := ParseHosts(l.Text)
		for _, h := range hosts {
			if !slices.ContainsFunc(out, func(o Host) bool { return o.Name == h.Name }) {
				out = append(out, h)
			}
		}
	}
	return
}

func (g *Gateway) HostLists() []HostList {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return slices.Clone(g.state.HostLists)
}

// Hosts returns the names in use.
func (g *Gateway) Hosts() []Host {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.hosts
}

// SaveHosts creates a list, already on, or changes the one with id.
func (g *Gateway) SaveHosts(id, name, text string) error {
	name, err := cleanName(name)
	if err != nil {
		return err
	}
	if len(text) > 64<<10 {
		return errors.New("Il testo è troppo lungo.")
	}
	hosts, err := ParseHosts(text)
	if err != nil {
		return err
	}
	if len(hosts) == 0 {
		return errors.New("Scrivi almeno una riga: l'indirizzo, poi il nome.")
	}
	return g.changeHosts(func(list []HostList) ([]HostList, error) {
		if slices.ContainsFunc(list, func(l HostList) bool { return l.ID != id && strings.EqualFold(l.Name, name) }) {
			return nil, errors.New("C'è già un elenco con questo nome.")
		}
		if id == "" {
			return append(list, HostList{ID: rand.Text(), Name: name, Text: text, On: true}), nil
		}
		i := slices.IndexFunc(list, func(l HostList) bool { return l.ID == id })
		if i < 0 {
			return nil, errors.New("Questo elenco non c'è più.")
		}
		list[i].Name, list[i].Text = name, text
		return list, nil
	})
}

// UseHosts turns a list on or off, at once.
func (g *Gateway) UseHosts(id string, on bool) error {
	return g.changeHosts(func(list []HostList) ([]HostList, error) {
		for i := range list {
			if list[i].ID == id {
				list[i].On = on
			}
		}
		return list, nil
	})
}

func (g *Gateway) DeleteHosts(id string) error {
	return g.changeHosts(func(list []HostList) ([]HostList, error) {
		return slices.DeleteFunc(list, func(l HostList) bool { return l.ID == id }), nil
	})
}

func (g *Gateway) changeHosts(change func([]HostList) ([]HostList, error)) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	list, err := change(slices.Clone(g.state.HostLists))
	if err != nil {
		return err
	}
	hosts := merge(list)
	if len(hosts) > MaxHosts {
		return fmt.Errorf("Troppi nomi accesi insieme: al massimo %d. Spegni un altro elenco.", MaxHosts)
	}
	next := g.state
	next.HostLists = list
	if err := state.Save(g.path, next); err != nil {
		return err
	}
	g.state, g.hosts = next, hosts
	return nil
}
