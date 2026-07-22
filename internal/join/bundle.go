// Package join implements Join Token and Bundle (§7.2 / §22).
package join

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

const DefaultTokenTTL = 15 * time.Minute

// Bundle is the one-shot install payload (§7.2).
type Bundle struct {
	Version                 int      `json:"version"`
	NetworkID               string   `json:"network_id"`
	JoinToken               string   `json:"join_token"`
	ExpiresAt               string   `json:"expires_at"`
	ControllerEndpoints     []string `json:"controller_endpoints"`
	ControllerCAFingerprint string   `json:"controller_ca_fingerprint"`
	ControllerCommandPubkey string   `json:"controller_command_pubkey"`
	BootstrapSHA256         string   `json:"bootstrap_sha256"`
	Nonce                   string   `json:"nonce"`
}

// IssueResult is returned once when creating a token; raw token must not be logged.
type IssueResult struct {
	TokenID        string
	TokenHash      string
	RawToken       string
	Nonce          string
	ExpiresAt      time.Time
	Bundle         Bundle
	InstallCommand string
}

// IssueToken creates a new one-time join token metadata.
func IssueToken(networkID string, endpoints []string, caFP, cmdPubB64, bootstrapSHA256 string, ttl time.Duration) (*IssueResult, error) {
	if strings.TrimSpace(cmdPubB64) == "" {
		return nil, fmt.Errorf("join: controller command pubkey required")
	}
	if ttl <= 0 {
		ttl = DefaultTokenTTL
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	rawToken := base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(rawToken))
	exp := time.Now().UTC().Add(ttl)
	b := Bundle{
		Version: 1, NetworkID: networkID,
		JoinToken: rawToken, ExpiresAt: exp.Format(time.RFC3339),
		ControllerEndpoints: endpoints, ControllerCAFingerprint: caFP,
		ControllerCommandPubkey: cmdPubB64, BootstrapSHA256: bootstrapSHA256,
		Nonce: hex.EncodeToString(nonce),
	}
	bundleJSON, err := json.Marshal(b)
	if err != nil {
		return nil, err
	}
	b64 := base64.RawURLEncoding.EncodeToString(bundleJSON)
	cmd := fmt.Sprintf("echo %s | sudo wiremesh-bootstrap node-install --data-dir /var/lib/wiremesh", b64)
	return &IssueResult{
		TokenID:        uuid.NewString(),
		TokenHash:      hex.EncodeToString(sum[:]),
		RawToken:       rawToken,
		Nonce:          hex.EncodeToString(nonce),
		ExpiresAt:      exp,
		Bundle:         b,
		InstallCommand: cmd,
	}, nil
}

// HashToken returns sha256 hex of the raw join token for DB storage (§22).
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// ParseBundleJSON accepts raw JSON or base64url-wrapped JSON from install pipe.
func ParseBundleJSON(raw []byte) (*Bundle, error) {
	s := string(bytesTrim(raw))
	if dec, err := base64.RawURLEncoding.DecodeString(s); err == nil && len(dec) > 0 && dec[0] == '{' {
		raw = dec
	}
	var b Bundle
	if err := json.Unmarshal(raw, &b); err != nil {
		return nil, err
	}
	if b.Version != 1 || b.JoinToken == "" || b.NetworkID == "" {
		return nil, fmt.Errorf("join: incomplete bundle")
	}
	return &b, nil
}

func bytesTrim(b []byte) []byte {
	for len(b) > 0 && (b[0] == ' ' || b[0] == '\n') {
		b = b[1:]
	}
	for len(b) > 0 && (b[len(b)-1] == ' ' || b[len(b)-1] == '\n') {
		b = b[:len(b)-1]
	}
	return b
}
