package gateway

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

const dnsTimeout = 5 * time.Second

// lookup finds a name in the host lists. domain is the customer's.
func lookup(hosts []Host, domain, name string) (netip.Addr, bool) {
	short := name
	for _, suffix := range []string{LocalSuffix, strings.ToLower(domain)} {
		if s, ok := strings.CutSuffix(name, "."+suffix); ok && suffix != "" && !strings.Contains(s, ".") {
			short = s
		}
	}
	for _, n := range []string{name, short} {
		for _, h := range hosts {
			if h.Name == n {
				return h.IP, true
			}
		}
	}
	return netip.Addr{}, false
}

// serveDNS answers the names of a Mac: first those in the host lists, then the
// customer's DNS server.
func (g *Gateway) serveDNS(in net.Conn, src netip.Addr) {
	slots := make(chan struct{}, 16)
	buf := make([]byte, 4096)
	for {
		in.SetReadDeadline(time.Now().Add(15 * time.Second))
		n, err := in.Read(buf)
		if err != nil {
			return
		}
		query := append([]byte(nil), buf[:n]...)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots }()
			if answer := g.answer(query, src); answer != nil {
				in.Write(answer)
			}
		}()
	}
}

// answer returns nil when there is nothing to say.
func (g *Gateway) answer(query []byte, src netip.Addr) []byte {
	var p dnsmessage.Parser
	h, err := p.Start(query)
	if err != nil || h.Response {
		return nil
	}
	q, err := p.Question()
	if err != nil {
		return nil
	}
	v := g.VPN()
	name := strings.ToLower(strings.TrimSuffix(q.Name.String(), "."))
	ip, known := lookup(g.Hosts(), v.Domain, name)
	switch {
	case known:
		return reply(h, q, dnsmessage.RCodeSuccess, ip)
	case !v.Connected:
		return reply(h, q, dnsmessage.RCodeServerFailure)
	case strings.HasSuffix(name, "."+LocalSuffix):
		return reply(h, q, dnsmessage.RCodeNameError)
	case len(v.DNS) > 0:
		out, err := g.dial("udp", src, netip.AddrPortFrom(GatewayIP, dnsPort))
		if err != nil {
			return reply(h, q, dnsmessage.RCodeServerFailure)
		}
		defer out.Close()
		out.SetDeadline(time.Now().Add(dnsTimeout))
		buf := make([]byte, 64<<10)
		if _, err := out.Write(query); err != nil {
			return nil
		}
		n, err := out.Read(buf)
		if err != nil {
			return nil
		}
		return buf[:n]
	}
	// A VPN without DNS: names near the saved ones, such as www.cliente.it
	// when only cliente.it is saved, are what this PC says.
	if q.Type != dnsmessage.TypeA {
		return reply(h, q, dnsmessage.RCodeSuccess)
	}
	ctx, cancel := context.WithTimeout(context.Background(), dnsTimeout)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", name+".")
	if err != nil {
		return reply(h, q, dnsmessage.RCodeNameError)
	}
	return reply(h, q, dnsmessage.RCodeSuccess, ips...)
}

func reply(h dnsmessage.Header, q dnsmessage.Question, code dnsmessage.RCode, ips ...netip.Addr) []byte {
	m := dnsmessage.Message{Header: dnsmessage.Header{ID: h.ID, Response: true, OpCode: h.OpCode, RecursionDesired: h.RecursionDesired,
		RecursionAvailable: true, RCode: code}, Questions: []dnsmessage.Question{q}}
	if q.Type == dnsmessage.TypeA {
		for _, ip := range ips {
			m.Answers = append(m.Answers, dnsmessage.Resource{ // short life: the VPN can change
				Header: dnsmessage.ResourceHeader{Name: q.Name, Type: q.Type, Class: q.Class, TTL: 10},
				Body:   &dnsmessage.AResource{A: ip.Unmap().As4()}})
		}
	}
	out, err := m.Pack()
	if err != nil {
		return nil
	}
	return out
}
