// Package keys holds the Curve25519 identity shared by WireGuard and the relay.
package keys

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"

	"golang.org/x/crypto/curve25519"
)

// Key is a Curve25519 public or private key.
type Key [32]byte

// NewPrivate returns a new clamped private key.
func NewPrivate() Key {
	var k Key
	rand.Read(k[:]) // never fails since Go 1.24
	k[0] &= 248
	k[31] = (k[31] & 127) | 64
	return k
}

// Public returns the public key of a private key.
func (k Key) Public() Key {
	out, err := curve25519.X25519(k[:], curve25519.Basepoint)
	if err != nil {
		panic(err) // impossible with the base point
	}
	return Key(out)
}

func (k Key) Hex() string    { return hex.EncodeToString(k[:]) }
func (k Key) String() string { return base64.StdEncoding.EncodeToString(k[:]) }
func (k Key) IsZero() bool   { return k == Key{} }

func (k Key) MarshalText() ([]byte, error) { return []byte(k.String()), nil }

func (k *Key) UnmarshalText(b []byte) error {
	raw, err := base64.StdEncoding.DecodeString(string(b))
	if err != nil || len(raw) != 32 {
		return fmt.Errorf("invalid key")
	}
	*k = Key(raw)
	return nil
}

// ParseHex reads a key in the format used by WireGuard's configuration protocol.
func ParseHex(s string) (Key, error) {
	raw, err := hex.DecodeString(s)
	if err != nil || len(raw) != 32 {
		return Key{}, fmt.Errorf("invalid key")
	}
	return Key(raw), nil
}
