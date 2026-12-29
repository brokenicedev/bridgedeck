// Package link is the connection from a Mac or a gateway to the relay.
//
// The relay only moves opaque datagrams between public keys: WireGuard
// encrypts and authenticates everything end to end.
package link

import (
	"crypto/rand"

	"bridgedeck/gateway/internal/keys"

	"golang.org/x/crypto/nacl/box"
)

// Binary frames, one per WebSocket message. The first byte is the type.
const (
	FrameData      = 1 // [peer key][packet]; peer is the destination going up, the source coming down
	FrameAllow     = 2 // gateway to relay: [key]*, the complete list of paired Macs
	FramePairAsk   = 3 // like FramePair, asks the gateway to show a code: [key][Mac name]
	FramePair      = 4 // Mac to relay: [gateway key][payload]; relay to gateway: [Mac key][payload]
	FramePairReply = 5 // gateway to relay: [Mac key][payload]; relay to Mac: [gateway key][payload]
	FramePeerGone  = 6 // relay to Mac: [gateway key], gateway offline or Mac not paired
)

const (
	MaxMessage = 16 << 10
	MaxPacket  = 2 << 10

	RoleGateway = "gateway"
	RoleClient  = "client"
)

const authContext = "bridgedeck-relay-v1"

// Hello is the first message, relay to peer. The key lives for one connection.
type Hello struct {
	RelayKey  keys.Key `json:"relay_key"`
	Challenge []byte   `json:"challenge"`
}

// Auth proves that the peer owns the private half of Key.
type Auth struct {
	Role  string   `json:"role"`
	Key   keys.Key `json:"key"`
	Token string   `json:"token,omitempty"`
	Nonce []byte   `json:"nonce"`
	Proof []byte   `json:"proof"`
}

func NewAuth(h Hello, role, token string, priv keys.Key) Auth {
	var nonce [24]byte
	rand.Read(nonce[:])
	relay, secret := [32]byte(h.RelayKey), [32]byte(priv)
	msg := append([]byte(authContext), h.Challenge...)
	return Auth{Role: role, Key: priv.Public(), Token: token, Nonce: nonce[:],
		Proof: box.Seal(nil, msg, &nonce, &relay, &secret)}
}

// Verify checks a proof with the relay's private key for this connection.
func (a Auth) Verify(relayPriv keys.Key, challenge []byte) bool {
	if len(a.Nonce) != 24 {
		return false
	}
	nonce, pub, secret := [24]byte(a.Nonce), [32]byte(a.Key), [32]byte(relayPriv)
	msg, ok := box.Open(nil, a.Proof, &nonce, &pub, &secret)
	return ok && string(msg) == authContext+string(challenge)
}

// Frame builds a frame from its type and parts.
func Frame(kind byte, parts ...[]byte) []byte {
	n := 1
	for _, p := range parts {
		n += len(p)
	}
	out := make([]byte, 1, n)
	out[0] = kind
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}
