// Package relay lets Macs and gateways meet from any network.
//
// Gateways need the relay token. Macs do not, but can only reach a gateway
// that has paired them.
package relay

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"net/http"
	"sync"
	"time"

	"bridgedeck/gateway/internal/keys"
	"bridgedeck/gateway/internal/link"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const (
	maxPeers        = 2000
	maxPairMessages = 5 // per connection
)

type peer struct {
	key     keys.Key
	gateway bool
	out     chan []byte
	cancel  context.CancelFunc

	// Guarded by Server.mu, gateways only.
	allow map[keys.Key]bool
}

type Server struct {
	token string
	log   func(format string, args ...any)

	mu    sync.RWMutex
	peers map[keys.Key]*peer
	conns int
}

func New(token string, log func(format string, args ...any)) *Server {
	return &Server{token: token, log: log, peers: map[keys.Key]*peer{}}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	full := s.conns >= maxPeers
	if !full {
		s.conns++
	}
	s.mu.Unlock()
	if full {
		http.Error(w, "relay full", http.StatusServiceUnavailable)
		return
	}
	defer func() { s.mu.Lock(); s.conns--; s.mu.Unlock() }()

	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(link.MaxMessage)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	auth, ok := s.login(ctx, c)
	if !ok {
		c.Close(websocket.StatusPolicyViolation, "login refused")
		return
	}
	p := &peer{key: auth.Key, gateway: auth.Role == link.RoleGateway,
		out: make(chan []byte, 1024), cancel: cancel}
	s.add(p)
	defer s.remove(p)
	s.log("connected %s %.8s", auth.Role, p.key)
	defer s.log("disconnected %s %.8s", auth.Role, p.key)

	go p.writeLoop(ctx, c)
	s.readLoop(ctx, c, p)
}

func (s *Server) login(parent context.Context, c *websocket.Conn) (link.Auth, bool) {
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	priv := keys.NewPrivate()
	hello := link.Hello{RelayKey: priv.Public(), Challenge: make([]byte, 32)}
	rand.Read(hello.Challenge)
	var a link.Auth
	if wsjson.Write(ctx, c, hello) != nil || wsjson.Read(ctx, c, &a) != nil {
		return a, false
	}
	if !a.Verify(priv, hello.Challenge) {
		return a, false
	}
	switch a.Role {
	case link.RoleClient:
	case link.RoleGateway:
		if s.token == "" || subtle.ConstantTimeCompare([]byte(a.Token), []byte(s.token)) != 1 {
			return a, false
		}
	default:
		return a, false
	}
	return a, wsjson.Write(ctx, c, struct{ OK bool }{true}) == nil
}

func (s *Server) add(p *peer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old := s.peers[p.key]; old != nil {
		old.cancel()
	}
	s.peers[p.key] = p
}

func (s *Server) remove(p *peer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.peers[p.key] == p {
		delete(s.peers, p.key)
	}
}

func (p *peer) send(frame []byte) {
	select {
	case p.out <- frame:
	default: // slow peer: drop, WireGuard's payload retransmits
	}
}

func (p *peer) writeLoop(ctx context.Context, c *websocket.Conn) {
	defer p.cancel()
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		wctx, cancel := context.WithTimeout(ctx, 40*time.Second)
		var err error
		select {
		case <-ctx.Done():
			err = ctx.Err()
		case <-ping.C:
			err = c.Ping(wctx)
		case frame := <-p.out:
			err = c.Write(wctx, websocket.MessageBinary, frame)
		}
		cancel()
		if err != nil {
			return
		}
	}
}

func (s *Server) readLoop(ctx context.Context, c *websocket.Conn, p *peer) {
	pairs := 0
	for {
		_, msg, err := c.Read(ctx)
		if err != nil || len(msg) == 0 {
			return
		}
		body := msg[1:]
		switch msg[0] {
		case link.FrameData:
			if len(body) < 32 || len(body) > 32+link.MaxPacket {
				continue
			}
			s.forward(p, keys.Key(body[:32]), body[32:])
		case link.FrameAllow:
			if p.gateway {
				allow := map[keys.Key]bool{}
				for ; len(body) >= 32; body = body[32:] {
					allow[keys.Key(body[:32])] = true
				}
				s.mu.Lock()
				p.allow = allow
				s.mu.Unlock()
			}
		case link.FramePairAsk, link.FramePair:
			if pairs++; pairs > maxPairMessages {
				return
			}
			if p.gateway || len(body) < 32 {
				continue
			}
			s.mu.RLock()
			gw := s.peers[keys.Key(body[:32])]
			s.mu.RUnlock()
			if gw == nil || !gw.gateway {
				p.send(link.Frame(link.FramePeerGone, body[:32]))
				continue
			}
			gw.send(link.Frame(msg[0], p.key[:], body[32:]))
		case link.FramePairReply:
			if !p.gateway || len(body) < 32 {
				continue
			}
			s.mu.RLock()
			dst := s.peers[keys.Key(body[:32])]
			s.mu.RUnlock()
			if dst != nil && !dst.gateway {
				dst.send(link.Frame(link.FramePairReply, p.key[:], body[32:]))
			}
		}
	}
}

// forward moves a packet between a gateway and a Mac it has paired.
func (s *Server) forward(from *peer, to keys.Key, data []byte) {
	s.mu.RLock()
	dst := s.peers[to]
	ok := dst != nil && dst.gateway != from.gateway
	if ok && from.gateway {
		ok = from.allow[to]
	} else if ok {
		ok = dst.allow[from.key]
	}
	s.mu.RUnlock()
	if ok {
		dst.send(link.Frame(link.FrameData, from.key[:], data))
	} else if !from.gateway {
		from.send(link.Frame(link.FramePeerGone, to[:]))
	}
}
