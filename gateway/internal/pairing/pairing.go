// Package pairing authenticates the key exchange between a Mac and a gateway
// with a short one-time code, without trusting the network in between.
//
// The code has 40 random bits. Argon2id turns it into the MAC key, so an
// attacker who sees the messages cannot find it before it expires.
package pairing

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/netip"
	"strings"
	"time"

	"bridgedeck/gateway/internal/keys"

	"golang.org/x/crypto/argon2"
)

const (
	alphabet    = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ" // 32 symbols, no 0/O or 1/I
	codeLen     = 8
	Lifetime    = 10 * time.Minute
	MaxFailures = 5
)

var (
	ErrCode   = errors.New("wrong or expired code")
	ErrFormat = errors.New("the code has 8 letters and digits")
)

// Code is valid for one Mac and one gateway.
type Code struct{ key []byte }

// NewCode returns a code in printable form, like K7QF-29XM.
func NewCode() string {
	raw := make([]byte, codeLen)
	rand.Read(raw)
	for i := range raw {
		raw[i] = alphabet[raw[i]&31]
	}
	return string(raw[:4]) + "-" + string(raw[4:])
}

func ParseCode(s string, gateway, client keys.Key) (Code, error) {
	s = strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(s)))
	if len(s) != codeLen || strings.Trim(s, alphabet) != "" {
		return Code{}, ErrFormat
	}
	salt := append([]byte("bridgedeck-pair-v2"), gateway[:]...)
	salt = append(salt, client[:]...)
	return Code{argon2.IDKey([]byte(s), salt, 3, 64<<10, 4, 32)}, nil
}

type Request struct {
	Name  string `json:"name"`
	Nonce []byte `json:"nonce"`
}

type Reply struct {
	Name      string     `json:"name"`
	TunnelIP  netip.Addr `json:"tunnel_ip"`
	GatewayIP netip.Addr `json:"gateway_ip"`
}

type envelope struct {
	Body []byte `json:"body"`
	MAC  []byte `json:"mac"`
}

func (c Code) mac(parts ...[]byte) []byte {
	h := hmac.New(sha256.New, c.key)
	for _, p := range parts {
		sum := sha256.Sum256(p) // fixed length, so parts cannot run together
		h.Write(sum[:])
	}
	return h.Sum(nil)
}

func seal(body any, mac func([]byte) []byte) []byte {
	b, _ := json.Marshal(body)
	out, _ := json.Marshal(envelope{b, mac(b)})
	return out
}

func open(raw []byte, body any, mac func([]byte) []byte) error {
	var e envelope
	if json.Unmarshal(raw, &e) != nil || !hmac.Equal(e.MAC, mac(e.Body)) {
		return ErrCode
	}
	return json.Unmarshal(e.Body, body)
}

func (c Code) requestMAC(client keys.Key) func([]byte) []byte {
	return func(b []byte) []byte { return c.mac([]byte("request"), client[:], b) }
}

func (c Code) replyMAC(gateway, client keys.Key, nonce []byte) func([]byte) []byte {
	return func(b []byte) []byte { return c.mac([]byte("reply"), gateway[:], client[:], nonce, b) }
}

// SealRequest returns the message for the gateway and the nonce its reply must match.
func (c Code) SealRequest(client keys.Key, name string) (msg, nonce []byte) {
	nonce = make([]byte, 32)
	rand.Read(nonce)
	return seal(Request{name, nonce}, c.requestMAC(client)), nonce
}

func (c Code) OpenRequest(client keys.Key, raw []byte) (r Request, err error) {
	err = open(raw, &r, c.requestMAC(client))
	return
}

func (c Code) SealReply(gateway, client keys.Key, nonce []byte, r Reply) []byte {
	return seal(r, c.replyMAC(gateway, client, nonce))
}

func (c Code) OpenReply(gateway, client keys.Key, nonce, raw []byte) (r Reply, err error) {
	err = open(raw, &r, c.replyMAC(gateway, client, nonce))
	return
}
