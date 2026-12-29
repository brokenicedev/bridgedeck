package gateway

import (
	"context"
	"io"
	"net"
	"net/netip"
	"sync"
	"time"

	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
	"gvisor.dev/gvisor/pkg/waiter"
)

const (
	dialTimeout    = 10 * time.Second
	udpIdle        = 2 * time.Minute
	maxUDPSessions = 1024
	dnsPort        = 53
)

func (g *Gateway) installForwarders() {
	t := tcp.NewForwarder(g.tun.stack, 0, 1024, g.forwardTCP)
	g.tun.stack.SetTransportProtocolHandler(tcp.ProtocolNumber, t.HandlePacket)
	u := udp.NewForwarder(g.tun.stack, g.forwardUDP)
	g.tun.stack.SetTransportProtocolHandler(udp.ProtocolNumber, u.HandlePacket)
}

func addrPort(a tcpip.Address, port uint16) netip.AddrPort {
	return netip.AddrPortFrom(netip.AddrFrom4(a.As4()), port)
}

// dial opens a normal Windows socket to where a Mac wants to go. DNS queries
// sent to the gateway go to the customer's DNS server.
func (g *Gateway) dial(network string, src netip.Addr, dst netip.AddrPort) (net.Conn, error) {
	vpn := g.VPN()
	target := dst
	isDNS := dst.Addr() == GatewayIP && dst.Port() == dnsPort
	if isDNS {
		if !vpn.Connected || len(vpn.DNS) == 0 {
			return nil, net.ErrClosed
		}
		target = netip.AddrPortFrom(vpn.DNS[0], dnsPort)
	} else if !vpn.Allows(dst.Addr()) {
		g.log("%s -> %s %s: rifiutato, non è una rete del cliente o la VPN è disconnessa", g.peerName(src), network, dst)
		return nil, net.ErrClosed
	}
	ctx, cancel := context.WithTimeout(context.Background(), dialTimeout)
	defer cancel()
	conn, err := g.dialer(ctx, network, vpn.LocalIP, target)
	switch {
	case err != nil:
		g.log("%s -> %s %s: %v", g.peerName(src), network, target, err)
	case !isDNS:
		g.log("%s -> %s %s", g.peerName(src), network, target)
	}
	return conn, err
}

// systemDial binds to the VPN address: if the VPN drops, the connection fails
// instead of leaving through the office network.
func systemDial(ctx context.Context, network string, local netip.Addr, dst netip.AddrPort) (net.Conn, error) {
	var d net.Dialer
	if local.IsValid() {
		d.Control = bindTo(local)
		if network == "tcp" {
			d.LocalAddr = net.TCPAddrFromAddrPort(netip.AddrPortFrom(local, 0))
		} else {
			d.LocalAddr = net.UDPAddrFromAddrPort(netip.AddrPortFrom(local, 0))
		}
	}
	return d.DialContext(ctx, network, dst.String())
}

func (g *Gateway) forwardTCP(r *tcp.ForwarderRequest) {
	id := r.ID()
	// Dial first, so the Mac sees a refused connection when the server refuses.
	out, err := g.dial("tcp", netip.AddrFrom4(id.RemoteAddress.As4()), addrPort(id.LocalAddress, id.LocalPort))
	if err != nil {
		r.Complete(true)
		return
	}
	defer out.Close()
	defer g.track(out)()
	var wq waiter.Queue
	ep, terr := r.CreateEndpoint(&wq)
	r.Complete(terr != nil)
	if terr != nil {
		return
	}
	// Notice Macs that disappeared (closed lid, lost network).
	ep.SocketOptions().SetKeepAlive(true)
	idle, interval := tcpip.KeepaliveIdleOption(time.Minute), tcpip.KeepaliveIntervalOption(30*time.Second)
	ep.SetSockOpt(&idle)
	ep.SetSockOpt(&interval)
	in := gonet.NewTCPConn(&wq, ep)
	defer in.Close()

	var wg sync.WaitGroup
	wg.Go(func() { copyHalf(out, in) })
	copyHalf(in, out)
	wg.Wait()
}

// copyHalf copies one direction and passes on its end, keeping the other open.
func copyHalf(dst, src net.Conn) {
	_, err := io.Copy(dst, src)
	if cw, ok := dst.(interface{ CloseWrite() error }); ok && err == nil {
		cw.CloseWrite()
		return
	}
	dst.Close()
	src.Close()
}

func (g *Gateway) forwardUDP(r *udp.ForwarderRequest) {
	select {
	case g.udpSlots <- struct{}{}:
	default:
		return
	}
	id := r.ID()
	var wq waiter.Queue
	ep, terr := r.CreateEndpoint(&wq)
	if terr != nil {
		<-g.udpSlots
		return
	}
	in := gonet.NewUDPConn(&wq, ep)
	go func() {
		defer func() { <-g.udpSlots }()
		defer in.Close()
		src := netip.AddrFrom4(id.RemoteAddress.As4())
		if dst := addrPort(id.LocalAddress, id.LocalPort); dst.Addr() == GatewayIP && dst.Port() == dnsPort {
			g.serveDNS(in, src)
			return
		}
		out, err := g.dial("udp", src, addrPort(id.LocalAddress, id.LocalPort))
		if err != nil {
			return
		}
		defer out.Close()
		defer g.track(out)()
		go copyUDP(out, in, udpIdle)
		copyUDP(in, out, udpIdle)
	}()
}

func copyUDP(dst, src net.Conn, idle time.Duration) {
	// Either direction keeps the session alive.
	buf := make([]byte, 64<<10)
	for {
		n, err := src.Read(buf)
		if err != nil {
			dst.Close()
			src.Close()
			return
		}
		deadline := time.Now().Add(idle)
		src.SetReadDeadline(deadline)
		dst.SetReadDeadline(deadline)
		if _, err := dst.Write(buf[:n]); err != nil {
			dst.Close()
			src.Close()
			return
		}
	}
}
