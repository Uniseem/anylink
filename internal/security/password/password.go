// Package password provides Argon2id admin hashing (§22).
package password

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"fmt"

	"golang.org/x/crypto/argon2"
)

const (
	timeCost    = 3
	memoryCost  = 64 * 1024
	parallelism = 4
	saltLen     = 16
	keyLen      = 32
)

// Hash stores Argon2id parameters and digest.
type Hash struct {
	Salt []byte `json:"salt"`
	Hash []byte `json:"hash"`
}

// HashPassword derives an Argon2id hash from password.
func HashPassword(password string) (Hash, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return Hash{}, err
	}
	sum := argon2.IDKey([]byte(password), salt, timeCost, memoryCost, parallelism, keyLen)
	return Hash{Salt: salt, Hash: sum}, nil
}

// Verify compares password against stored hash.
func (h Hash) Verify(password string) bool {
	got := argon2.IDKey([]byte(password), h.Salt, timeCost, memoryCost, parallelism, keyLen)
	return subtle.ConstantTimeCompare(got, h.Hash) == 1
}

// MarshalFile serializes hash for identity/admin.json.
func (h Hash) MarshalFile() ([]byte, error) {
	return json.Marshal(h)
}

// UnmarshalFile loads hash from disk.
func UnmarshalFile(b []byte) (Hash, error) {
	var h Hash
	if err := json.Unmarshal(b, &h); err != nil {
		return Hash{}, err
	}
	if len(h.Salt) == 0 || len(h.Hash) == 0 {
		return Hash{}, fmt.Errorf("password: empty hash file")
	}
	return h, nil
}
