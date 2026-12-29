package link

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"sync"
	"time"

	"bridgedeck/gateway/internal/discovery"
	"bridgedeck/gateway/internal/keys"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const (
	queueLen = 1024 // packets
	maxDelay = 5 * time.Second
)

type Config struct {
	URLs  func() []string // addresses to try, in order
	Role  string
	Token string
	Key   keys.Key

	// Callbacks run on the read loop: they must not block.
	OnState     func(connected bool, err error)
	OnPairAsk   func(from keys.Key, name []byte)
	OnPair      func(from keys.Key, payload []byte)
	OnPairReply func(from keys.Key, payload []byte)
	OnPeerGone  func(peer keys.Key)
}

type Packet struct {
	Peer keys.Key
	Data []byte
}

// Link keeps a relay connection open, reconnecting when it drops.
type Link struct {
	cfg Config
	in  chan Packet
	out chan []byte
	ctl chan struct{} // allow list changed

	mu    sync.Mutex
	allow []keys.Key
	url   string
}

// CheckURL refuses unencrypted connections, except to this computer and, for Macs
// (which send no token), to the local network. WireGuard encrypts the traffic anyway.
func CheckURL(raw, role string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if u.Scheme == "wss" && u.Host != "" {
		return nil
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if u.Scheme == "ws" && err == nil && (ip.IsLoopback() || role == RoleClient && discovery.Local(ip)) {
		return nil
	}
	return errors.New("the relay address must start with wss://")
}

func New(cfg Config) *Link {
	return &Link{cfg: cfg, in: make(chan Packet, queueLen), out: make(chan []byte, queueLen),
		ctl: make(chan struct{}, 1)}
}

// ErrNotFound means that no address is known yet.
var ErrNotFound = errors.New("gateway not found on this network")

// Packets delivers the datagrams received from peers.
func (l *Link) Packets() <-chan Packet { return l.in }

// Send queues a datagram. Like UDP, it drops it when the queue is full.
func (l *Link) Send(peer keys.Key, data []byte) { l.queue(Frame(FrameData, peer[:], data)) }

func (l *Link) SendPairAsk(gateway keys.Key, name string) {
	l.queue(Frame(FramePairAsk, gateway[:], []byte(name)))
}

func (l *Link) SendPair(gateway keys.Key, payload []byte) {
	l.queue(Frame(FramePair, gateway[:], payload))
}

func (l *Link) SendPairReply(to keys.Key, payload []byte) {
	l.queue(Frame(FramePairReply, to[:], payload))
}

func (l *Link) queue(frame []byte) {
	select {
	case l.out <- frame:
	default:
	}
}

// SetAllowed replaces the list of Macs the relay may connect to this gateway.
func (l *Link) SetAllowed(allow []keys.Key) {
	l.mu.Lock()
	l.allow = append([]keys.Key(nil), allow...)
	l.mu.Unlock()
	l.wake()
}

func (l *Link) wake() {
	select {
	case l.ctl <- struct{}{}:
	default:
	}
}

// Run connects and reconnects until ctx ends.
func (l *Link) Run(ctx context.Context) {
	delay := time.Second
	for ctx.Err() == nil {
		start := time.Now()
		err := l.session(ctx)
		if ctx.Err() != nil {
			return
		}
		l.state(false, err)
		if time.Since(start) > time.Minute {
			delay = time.Second
		}
		select {
		case <-ctx.Done():
		case <-time.After(delay):
		}
		delay = min(delay*2, maxDelay)
	}
}

func (l *Link) state(up bool, err error) {
	if l.cfg.OnState != nil {
		l.cfg.OnState(up, err)
	}
}

func (l *Link) session(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	c, err := l.connect(ctx)
	if err != nil {
		return err
	}
	defer c.CloseNow()
	l.state(true, nil)
	l.wake()

	writeErr := make(chan error, 1)
	go func() {
		err := l.writeLoop(ctx, c)
		writeErr <- err
		cancel()
	}()
	err = l.readLoop(ctx, c)
	cancel()
	if werr := <-writeErr; werr != nil && !errors.Is(werr, context.Canceled) {
		return werr
	}
	return err
}

// URL returns the address of the last connection.
func (l *Link) URL() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.url
}

func (l *Link) connect(ctx context.Context) (c *websocket.Conn, err error) {
	urls := l.cfg.URLs()
	// Announcements arrive every moment: give the first one time to come.
	for start := time.Now(); len(urls) == 0 && ctx.Err() == nil && time.Since(start) < 4*time.Second; {
		select {
		case <-ctx.Done():
		case <-time.After(250 * time.Millisecond):
		}
		urls = l.cfg.URLs()
	}
	err = ErrNotFound
	for _, u := range urls {
		if err = CheckURL(u, l.cfg.Role); err == nil {
			if c, err = l.dial(ctx, u); err == nil {
				l.mu.Lock()
				l.url = u
				l.mu.Unlock()
				return c, nil
			}
		}
	}
	return nil, err
}

func (l *Link) dial(parent context.Context, url string) (*websocket.Conn, error) {
	ctx, cancel := context.WithTimeout(parent, 6*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		return nil, err
	}
	c.SetReadLimit(MaxMessage)
	var hello Hello
	var ok struct{ OK bool }
	if err = wsjson.Read(ctx, c, &hello); err == nil {
		if err = wsjson.Write(ctx, c, NewAuth(hello, l.cfg.Role, l.cfg.Token, l.cfg.Key)); err == nil {
			err = wsjson.Read(ctx, c, &ok)
		}
	}
	if err != nil {
		c.CloseNow()
		return nil, fmt.Errorf("relay login: %w", err)
	}
	return c, nil
}

func (l *Link) writeLoop(ctx context.Context, c *websocket.Conn) error {
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	write := func(frame []byte) error {
		wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return c.Write(wctx, websocket.MessageBinary, frame)
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ping.C:
			pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := c.Ping(pctx)
			cancel()
			if err != nil {
				return err
			}
		case <-l.ctl:
			if l.cfg.Role != RoleGateway {
				continue
			}
			l.mu.Lock()
			allow := l.allow
			l.mu.Unlock()
			frame := []byte{FrameAllow}
			for _, k := range allow {
				frame = append(frame, k[:]...)
			}
			if err := write(frame); err != nil {
				return err
			}
		case frame := <-l.out:
			if err := write(frame); err != nil {
				return err
			}
		}
	}
}

func (l *Link) readLoop(ctx context.Context, c *websocket.Conn) error {
	for {
		_, msg, err := c.Read(ctx)
		if err != nil {
			return err
		}
		if len(msg) < 33 {
			continue
		}
		peer, data := keys.Key(msg[1:33]), msg[33:]
		switch msg[0] {
		case FrameData:
			select {
			case l.in <- Packet{peer, data}:
			default:
			}
		case FramePairAsk:
			if l.cfg.OnPairAsk != nil {
				l.cfg.OnPairAsk(peer, data)
			}
		case FramePair:
			if l.cfg.OnPair != nil {
				l.cfg.OnPair(peer, data)
			}
		case FramePairReply:
			if l.cfg.OnPairReply != nil {
				l.cfg.OnPairReply(peer, data)
			}
		case FramePeerGone:
			if l.cfg.OnPeerGone != nil {
				l.cfg.OnPeerGone(peer)
			}
		}
	}
}
