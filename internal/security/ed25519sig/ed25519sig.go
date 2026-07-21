// Package ed25519sig signs and verifies RFC 8785 canonical JSON bytes with Ed25519.
package ed25519sig

import (
	"crypto/ed25519"
	"errors"
	"fmt"
)

var (
	ErrInvalidKey     = errors.New("ed25519sig: invalid key size")
	ErrVerifyFailed   = errors.New("ed25519sig: signature verification failed")
	ErrEmptyMessage   = errors.New("ed25519sig: empty message")
)

// Sign returns an Ed25519 signature over message (typically JCS bytes).
func Sign(privateKey ed25519.PrivateKey, message []byte) ([]byte, error) {
	if len(privateKey) != ed25519.PrivateKeySize {
		return nil, ErrInvalidKey
	}
	if len(message) == 0 {
		return nil, ErrEmptyMessage
	}
	return ed25519.Sign(privateKey, message), nil
}

// Verify checks an Ed25519 signature over message.
func Verify(publicKey ed25519.PublicKey, message, signature []byte) error {
	if len(publicKey) != ed25519.PublicKeySize {
		return ErrInvalidKey
	}
	if len(message) == 0 {
		return ErrEmptyMessage
	}
	if len(signature) != ed25519.SignatureSize {
		return fmt.Errorf("%w: bad signature length", ErrVerifyFailed)
	}
	if !ed25519.Verify(publicKey, message, signature) {
		return ErrVerifyFailed
	}
	return nil
}
