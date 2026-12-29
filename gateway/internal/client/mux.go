package client

import (
	"encoding/binary"
	"net/netip"
	"os"
	"sync"
	"time"

	"golang.zx2c4.com/wireguard/tun"
)

// afInet precedes every IPv4 packet on a macOS utun interface.
const afInet = 2

// muxTun shares one tunnel address between the user space stack (customer
// browser, status) and a macOS network interface (every other program).
// Answers to connections opened by the user space stack go back to it; the
// rest goes to the interface. Only answers come in: what nobody here asked for is dropped.
type muxTun struct {
	tun.Device // user space stack
	ip         netip.Addr
	allowed    func(netip.Addr) bool
	out        chan []byte
	closed     chan struct{}
	once       sync.Once

	mu    sync.Mutex
	flows map[flow]use
	swept time.Time
	utun  *os.File
}

// use says who opened a connection, and when it was last heard.
type use struct {
	inner bool // the user space stack
	seen  time.Time
}

type flow struct {
	proto  byte
	local  uint16
	remote netip.AddrPort
}

func newMux(inner tun.Device, ip netip.Addr, allowed func(netip.Addr) bool) *muxTun {
	m := &muxTun{Device: inner, ip: ip, allowed: allowed, out: make(chan []byte, 256), closed: make(chan struct{}),
		flows: map[flow]use{}, swept: time.Now()}
	go m.readInner()
	return m
}

// attach starts using a utun interface; nil stops.
func (m *muxTun) attach(f *os.File) {
	m.mu.Lock()
	old := m.utun
	m.utun = f
	m.mu.Unlock()
	if old != nil {
		old.Close()
	}
	if f != nil {
		go m.readUtun(f)
	}
}

func (m *muxTun) send(p []byte) bool {
	select {
	case m.out <- p:
		return true
	case <-m.closed:
		return false
	}
}

// opened remembers the connection of an outgoing packet.
func (m *muxTun) opened(p []byte, inner bool) {
	if f, ok := parseFlow(p, true); ok {
		m.mu.Lock()
		m.flows[f] = use{inner, time.Now()}
		m.sweep()
		m.mu.Unlock()
	}
}

func (m *muxTun) readInner() {
	buf, sizes := make([]byte, 65535), []int{0}
	for {
		n, err := m.Device.Read([][]byte{buf}, sizes, 0)
		if err != nil {
			return
		}
		if n == 0 {
			continue
		}
		p := append([]byte(nil), buf[:sizes[0]]...)
		m.opened(p, true)
		if !m.send(p) {
			return
		}
	}
}

func (m *muxTun) readUtun(f *os.File) {
	buf := make([]byte, 65535)
	for {
		n, err := f.Read(buf)
		if err != nil {
			return
		}
		if n < 24 || buf[4]>>4 != 4 {
			continue
		}
		p := buf[4:n]
		src, dst := netip.AddrFrom4([4]byte(p[12:16])), netip.AddrFrom4([4]byte(p[16:20]))
		if src != m.ip || !m.allowed(dst) {
			continue // multicast and other system noise
		}
		m.opened(p, false)
		if !m.send(append([]byte(nil), p...)) {
			return
		}
	}
}

// Read gives WireGuard the next packet to encrypt.
func (m *muxTun) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	select {
	case p := <-m.out:
		sizes[0] = copy(bufs[0][offset:], p)
		return 1, nil
	case <-m.closed:
		return 0, os.ErrClosed
	}
}

// Write receives the packets decrypted by WireGuard.
func (m *muxTun) Write(bufs [][]byte, offset int) (int, error) {
	for _, b := range bufs {
		p := b[offset:]
		if len(p) < 20 || p[0]>>4 != 4 || netip.AddrFrom4([4]byte(p[16:20])) != m.ip {
			continue
		}
		inner, both := false, false
		f, ok := parseFlow(p, false)
		if !ok {
			// Fragments and control messages have no ports: the wrong side ignores them.
			if both = harmless(p) && m.allowed(netip.AddrFrom4([4]byte(p[12:16]))); !both {
				continue
			}
		}
		m.mu.Lock()
		utun := m.utun
		if ok {
			u, known := m.flows[f]
			if !known {
				m.mu.Unlock()
				continue
			}
			inner = u.inner
			m.flows[f] = use{inner, time.Now()}
		}
		m.mu.Unlock()
		if inner || both {
			if _, err := m.Device.Write([][]byte{b}, offset); err != nil {
				return 0, err
			}
		}
		if utun != nil && (!inner || both) {
			out := make([]byte, 4+len(p))
			binary.BigEndian.PutUint32(out, afInet)
			copy(out[4:], p)
			utun.Write(out) // a full queue loses the packet, as on any network
		}
	}
	return len(bufs), nil
}

// harmless accepts, among the packets without ports, the rest of a fragmented one,
// which is useless without its beginning, and the ICMP answers and errors.
func harmless(p []byte) bool {
	h := int(p[0]&15) * 4
	later := binary.BigEndian.Uint16(p[6:])&0x1fff != 0
	switch p[9] {
	case 6, 17:
		return later
	case 1:
		return later || h >= 20 && len(p) > h && (p[h] == 0 || p[h] == 3 || p[h] == 11)
	}
	return false
}

func (m *muxTun) Close() error {
	m.once.Do(func() { close(m.closed) })
	m.attach(nil)
	return m.Device.Close()
}

// sweep forgets old connections. It needs m.mu.
func (m *muxTun) sweep() {
	now := time.Now()
	if now.Sub(m.swept) < time.Minute {
		return
	}
	m.swept = now
	for f, u := range m.flows {
		if idle := now.Sub(u.seen); idle > 24*time.Hour || f.proto != 6 && idle > 5*time.Minute {
			delete(m.flows, f)
		}
	}
}

// parseFlow returns the connection of a TCP or UDP packet, seen from this Mac.
func parseFlow(p []byte, outgoing bool) (flow, bool) {
	if len(p) < 20 {
		return flow{}, false
	}
	h := int(p[0]&15) * 4
	proto := p[9]
	if proto != 6 && proto != 17 || binary.BigEndian.Uint16(p[6:])&0x1fff != 0 || h < 20 || len(p) < h+4 {
		return flow{}, false
	}
	src, dst := binary.BigEndian.Uint16(p[h:]), binary.BigEndian.Uint16(p[h+2:])
	if outgoing {
		return flow{proto, src, netip.AddrPortFrom(netip.AddrFrom4([4]byte(p[16:20])), dst)}, true
	}
	return flow{proto, dst, netip.AddrPortFrom(netip.AddrFrom4([4]byte(p[12:16])), src)}, true
}
