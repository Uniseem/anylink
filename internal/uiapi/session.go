package uiapi

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
)

const (
	sessionCookieName = "anylink_session"
	csrfHeaderName    = "X-CSRF-Token"
	sessionTTL        = 12 * time.Hour
)

var (
	ErrUnauthorized = errors.New("uiapi: unauthorized")
	ErrCSRF         = errors.New("uiapi: csrf")
	ErrBadPassword  = errors.New("uiapi: bad password")
)

// PasswordHash stores Argon2id parameters with the hash (§18.3).
type PasswordHash struct {
	Algo    string `json:"algo"`
	Time    uint32 `json:"time"`
	Memory  uint32 `json:"memory"`
	Threads uint8  `json:"threads"`
	Salt    []byte `json:"salt"`
	Hash    []byte `json:"hash"`
}

func HashPassword(password string) (PasswordHash, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return PasswordHash{}, err
	}
	ph := PasswordHash{
		Algo: "argon2id", Time: 3, Memory: 64 * 1024, Threads: 1, Salt: salt,
	}
	ph.Hash = argon2.IDKey([]byte(password), salt, ph.Time, ph.Memory, ph.Threads, 32)
	return ph, nil
}

func (ph PasswordHash) Verify(password string) bool {
	if ph.Algo != "argon2id" || len(ph.Hash) == 0 {
		return false
	}
	got := argon2.IDKey([]byte(password), ph.Salt, ph.Time, ph.Memory, ph.Threads, uint32(len(ph.Hash)))
	return subtle.ConstantTimeCompare(got, ph.Hash) == 1
}

// MarshalFile encodes the hash for disk (salt/hash as standard base64).
func (ph PasswordHash) MarshalFile() ([]byte, error) {
	type wire struct {
		Algo    string `json:"algo"`
		Time    uint32 `json:"time"`
		Memory  uint32 `json:"memory"`
		Threads uint8  `json:"threads"`
		SaltB64 string `json:"salt_b64"`
		HashB64 string `json:"hash_b64"`
	}
	return json.Marshal(wire{
		Algo: ph.Algo, Time: ph.Time, Memory: ph.Memory, Threads: ph.Threads,
		SaltB64: base64.StdEncoding.EncodeToString(ph.Salt),
		HashB64: base64.StdEncoding.EncodeToString(ph.Hash),
	})
}

// UnmarshalPasswordHashFile loads a hash written by MarshalFile.
func UnmarshalPasswordHashFile(b []byte) (PasswordHash, error) {
	var w struct {
		Algo    string `json:"algo"`
		Time    uint32 `json:"time"`
		Memory  uint32 `json:"memory"`
		Threads uint8  `json:"threads"`
		SaltB64 string `json:"salt_b64"`
		HashB64 string `json:"hash_b64"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return PasswordHash{}, err
	}
	salt, err := base64.StdEncoding.DecodeString(w.SaltB64)
	if err != nil {
		return PasswordHash{}, err
	}
	hash, err := base64.StdEncoding.DecodeString(w.HashB64)
	if err != nil {
		return PasswordHash{}, err
	}
	return PasswordHash{
		Algo: w.Algo, Time: w.Time, Memory: w.Memory, Threads: w.Threads,
		Salt: salt, Hash: hash,
	}, nil
}

type sessionRecord struct {
	hash     [32]byte
	csrf     string
	username string
	expires  time.Time
}

// SessionStore keeps only session ID hashes (§18.3).
type SessionStore struct {
	mu       sync.Mutex
	sessions map[[32]byte]sessionRecord
	now      func() time.Time
}

func NewSessionStore() *SessionStore {
	return &SessionStore{
		sessions: map[[32]byte]sessionRecord{},
		now:      time.Now,
	}
}

func hashSessionID(raw string) [32]byte {
	return sha256.Sum256([]byte(raw))
}

func (s *SessionStore) Create(username string) (rawID, csrf string, err error) {
	raw := make([]byte, 32)
	if _, err = rand.Read(raw); err != nil {
		return "", "", err
	}
	csrfBytes := make([]byte, 32)
	if _, err = rand.Read(csrfBytes); err != nil {
		return "", "", err
	}
	rawID = base64.RawURLEncoding.EncodeToString(raw)
	csrf = base64.RawURLEncoding.EncodeToString(csrfBytes)
	h := hashSessionID(rawID)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[h] = sessionRecord{
		hash: h, csrf: csrf, username: username, expires: s.now().Add(sessionTTL),
	}
	return rawID, csrf, nil
}

func (s *SessionStore) Delete(rawID string) {
	h := hashSessionID(rawID)
	s.mu.Lock()
	delete(s.sessions, h)
	s.mu.Unlock()
}

func (s *SessionStore) Lookup(rawID string) (username, csrf string, ok bool) {
	h := hashSessionID(rawID)
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.sessions[h]
	if !ok || s.now().After(rec.expires) {
		delete(s.sessions, h)
		return "", "", false
	}
	return rec.username, rec.csrf, true
}

// Rotate replaces an existing session (login success).
func (s *SessionStore) Rotate(oldRaw, username string) (rawID, csrf string, err error) {
	if oldRaw != "" {
		s.Delete(oldRaw)
	}
	return s.Create(username)
}

func setSessionCookie(w http.ResponseWriter, rawID string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    rawID,
		Path:     "/ui",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(sessionTTL.Seconds()),
	})
}

func clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/ui",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
}

func sessionRawFromRequest(r *http.Request) string {
	c, err := r.Cookie(sessionCookieName)
	if err != nil {
		return ""
	}
	return c.Value
}

// DebugSessionHashHex is test-only: proves store keeps hashes not raw IDs.
func (s *SessionStore) DebugSessionHashHex(rawID string) string {
	h := hashSessionID(rawID)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sessions[h]; !ok {
		return ""
	}
	return hex.EncodeToString(h[:])
}
