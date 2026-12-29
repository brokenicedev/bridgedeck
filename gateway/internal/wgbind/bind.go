// Package wgbind carries WireGuard packets over the relay instead of UDP.
// An endpoint is a peer's public key.
package wgbind

import (
	"net"
	"net/netip"
	"sync"

	"bridgedeck/gateway/internal/keys"
	"bridgedeck/gateway/internal/link"

	"golang.zx2c4.com/wireguard/conn"
)

type Bind struct {
	link *link.Link

	mu     sync.Mutex
	closed chan struct{}
}

func New(l *link.Link) *Bind { return &Bind{link: l} }

func (b *Bind) Open(port uint16) ([]conn.ReceiveFunc, uint16, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed != nil {
		return nil, 0, conn.ErrBindAlreadyOpen
	}
	closed := make(chan struct{})
	b.closed = closed
	recv := func(bufs [][]byte, sizes []int, eps []conn.Endpoint) (int, error) {
		select {
		case <-closed:
			return 0, net.ErrClosed
		case p := <-b.link.Packets():
			sizes[0] = 0 // ignored by WireGuard
			if len(p.Data) <= len(bufs[0]) {
				sizes[0] = copy(bufs[0], p.Data)
			}
			eps[0] = endpoint(p.Peer)
			return 1, nil
		}
	}
	return []conn.ReceiveFunc{recv}, port, nil
}

func (b *Bind) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed != nil {
		close(b.closed)
		b.closed = nil
	}
	return nil
}

func (b *Bind) Send(bufs [][]byte, ep conn.Endpoint) error {
	e, ok := ep.(endpoint)
	if !ok {
		return conn.ErrWrongEndpointType
	}
	for _, buf := range bufs {
		b.link.Send(keys.Key(e), buf)
	}
	return nil
}

func (b *Bind) ParseEndpoint(s string) (conn.Endpoint, error) {
	k, err := keys.ParseHex(s)
	return endpoint(k), err
}

func (b *Bind) SetMark(uint32) error { return nil }
func (b *Bind) BatchSize() int       { return 1 }

type endpoint keys.Key

func (e endpoint) ClearSrc()           {}
func (e endpoint) SrcToString() string { return "" }
func (e endpoint) DstToString() string { return keys.Key(e).Hex() }
func (e endpoint) DstToBytes() []byte  { return e[:] }
func (e endpoint) DstIP() netip.Addr   { return netip.Addr{} }
func (e endpoint) SrcIP() netip.Addr   { return netip.Addr{} }
