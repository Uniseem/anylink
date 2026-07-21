package wgdevice

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/hex"
	"fmt"
)

// KeyPair is a WireGuard Curve25519 key pair (hex-encoded, lowercase).
type KeyPair struct {
	PrivateHex string
	PublicHex  string
}

// GenerateKeyPair creates a new X25519 key pair suitable for UAPI.
func GenerateKeyPair() (KeyPair, error) {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return KeyPair{}, fmt.Errorf("wgdevice: generate key: %w", err)
	}
	return KeyPair{
		PrivateHex: hex.EncodeToString(priv.Bytes()),
		PublicHex:  hex.EncodeToString(priv.PublicKey().Bytes()),
	}, nil
}
