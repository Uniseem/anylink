// Package bootstrap serves anonymous Bootstrap digest checks for Join (T11 / §8.1.7).
package bootstrap

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
)

var ErrUnauthorized = errors.New("bootstrap: anonymous read not allowed for this digest")

// Store maps allowed anonymous bootstrap digests to blob bytes.
type Store struct {
	mu    sync.RWMutex
	allow map[string][]byte // sha256 hex -> content
}

func NewStore() *Store {
	return &Store{allow: map[string][]byte{}}
}

func (s *Store) PutAllowed(blob []byte) string {
	sum := sha256.Sum256(blob)
	h := hex.EncodeToString(sum[:])
	s.mu.Lock()
	s.allow[h] = append([]byte(nil), blob...)
	s.mu.Unlock()
	return h
}

// AnonymousGet returns the blob only if digest is in the Join Bundle allow-list.
func (s *Store) AnonymousGet(digestHex string) ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, ok := s.allow[digestHex]
	if !ok {
		return nil, ErrUnauthorized
	}
	return append([]byte(nil), b...), nil
}
