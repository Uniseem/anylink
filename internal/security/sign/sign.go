// Package sign holds controller command signing keys (§22 config Ed25519).
package sign

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
)

// KeyPair is an Ed25519 command signing key.
type KeyPair struct {
	Private ed25519.PrivateKey
	Public  ed25519.PublicKey
}

// GenerateKey creates a new Ed25519 key pair.
func GenerateKey() (KeyPair, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return KeyPair{}, err
	}
	return KeyPair{Private: priv, Public: pub}, nil
}

// Save writes hex-encoded keys to paths with 0600.
func (k KeyPair) Save(privPath, pubPath string) error {
	if err := os.WriteFile(privPath, []byte(hex.EncodeToString(k.Private)), 0o600); err != nil {
		return err
	}
	return os.WriteFile(pubPath, []byte(hex.EncodeToString(k.Public)), 0o600)
}

// LoadPrivate reads hex private key from disk.
func LoadPrivate(path string) (ed25519.PrivateKey, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	raw, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil {
		return nil, err
	}
	if len(raw) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("sign: bad private key length %d", len(raw))
	}
	return ed25519.PrivateKey(raw), nil
}

// LoadPublic reads hex public key from disk.
func LoadPublic(path string) (ed25519.PublicKey, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	raw, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil {
		return nil, err
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("sign: bad public key length %d", len(raw))
	}
	return ed25519.PublicKey(raw), nil
}

// PublicBase64URL returns base64url-encoded public key for Join Bundle.
func PublicBase64URL(pub ed25519.PublicKey) string {
	return base64.RawURLEncoding.EncodeToString(pub)
}

// Sign returns hex-encoded Ed25519 signature over message.
func Sign(priv ed25519.PrivateKey, msg []byte) []byte {
	return ed25519.Sign(priv, msg)
}

// Verify checks Ed25519 signature.
func Verify(pub ed25519.PublicKey, msg, sig []byte) bool {
	return ed25519.Verify(pub, msg, sig)
}

// PublicFromBase64URL decodes Join Bundle command pubkey.
func PublicFromBase64URL(s string) (ed25519.PublicKey, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, err
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("sign: bad public key length")
	}
	return ed25519.PublicKey(raw), nil
}
