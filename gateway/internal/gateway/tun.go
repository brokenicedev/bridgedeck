package gateway

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"sync"

	"golang.zx2c4.com/wireguard/tun"
	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/icmp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
)

const (
	nicID = 1
	MTU   = 1280
)

// netTun is a WireGuard device ending in a user space IPv4 stack that accepts
// packets for any destination, so connections can be reopened by this process.
type netTun struct {
	ep     *channel.Endpoint
	stack  *stack.Stack
	ip     netip.Addr
	events chan tun.Event
	ctx    context.Context
	cancel context.CancelFunc
	once   sync.Once
}

func newNetTun(ip netip.Addr) (*netTun, error) {
	t := &netTun{
		ep: channel.New(1024, MTU, ""),
		ip: ip,
		stack: stack.New(stack.Options{
			NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol},
			TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol, icmp.NewProtocol4},
		}),
		events: make(chan tun.Event, 1),
	}
	t.ctx, t.cancel = context.WithCancel(context.Background())
	sack := tcpip.TCPSACKEnabled(true)
	if err := t.stack.SetTransportProtocolOption(tcp.ProtocolNumber, &sack); err != nil {
		return nil, fmt.Errorf("SACK: %v", err)
	}
	// Keep one connection's window below the relay queues (1024 packets):
	// overflowing them on slow lines makes TCP collapse.
	snd := tcpip.TCPSendBufferSizeRangeOption{Min: 4 << 10, Default: 256 << 10, Max: 512 << 10}
	rcv := tcpip.TCPReceiveBufferSizeRangeOption{Min: 4 << 10, Default: 256 << 10, Max: 512 << 10}
	if err := t.stack.SetTransportProtocolOption(tcp.ProtocolNumber, &snd); err != nil {
		return nil, fmt.Errorf("send buffer: %v", err)
	}
	if err := t.stack.SetTransportProtocolOption(tcp.ProtocolNumber, &rcv); err != nil {
		return nil, fmt.Errorf("receive buffer: %v", err)
	}
	if err := t.stack.CreateNIC(nicID, t.ep); err != nil {
		return nil, fmt.Errorf("create NIC: %v", err)
	}
	addr := tcpip.ProtocolAddress{Protocol: ipv4.ProtocolNumber,
		AddressWithPrefix: tcpip.AddrFrom4(ip.As4()).WithPrefix()}
	if err := t.stack.AddProtocolAddress(nicID, addr, stack.AddressProperties{}); err != nil {
		return nil, fmt.Errorf("add address: %v", err)
	}
	// Accept packets for, and answer from, addresses that are not ours.
	if err := t.stack.SetPromiscuousMode(nicID, true); err != nil {
		return nil, fmt.Errorf("promiscuous mode: %v", err)
	}
	if err := t.stack.SetSpoofing(nicID, true); err != nil {
		return nil, fmt.Errorf("spoofing: %v", err)
	}
	t.stack.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: nicID}})
	t.events <- tun.EventUp
	return t, nil
}

func (t *netTun) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	pkt := t.ep.ReadContext(t.ctx)
	if pkt == nil {
		return 0, os.ErrClosed
	}
	defer pkt.DecRef()
	view := pkt.ToView()
	defer view.Release()
	sizes[0] = copy(bufs[0][offset:], view.AsSlice())
	return 1, nil
}

func (t *netTun) Write(bufs [][]byte, offset int) (int, error) {
	for _, b := range bufs {
		p := b[offset:]
		if len(p) < header.IPv4MinimumSize || p[0]>>4 != 4 {
			continue
		}
		// The stack would answer pings for any address, making unreachable
		// servers look alive. Only the gateway itself may answer.
		ip := header.IPv4(p)
		if ip.Protocol() == uint8(header.ICMPv4ProtocolNumber) && ip.DestinationAddress().As4() != t.ip.As4() {
			continue
		}
		pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(p)})
		t.ep.InjectInbound(ipv4.ProtocolNumber, pkt)
		pkt.DecRef()
	}
	return len(bufs), nil
}

func (t *netTun) Close() error {
	t.once.Do(func() {
		t.cancel()
		t.stack.Close()
		t.ep.Close()
		close(t.events)
	})
	return nil
}

func (t *netTun) File() *os.File           { return nil }
func (t *netTun) MTU() (int, error)        { return MTU, nil }
func (t *netTun) Name() (string, error)    { return "bridgedeck", nil }
func (t *netTun) Events() <-chan tun.Event { return t.events }
func (t *netTun) BatchSize() int           { return 1 }
