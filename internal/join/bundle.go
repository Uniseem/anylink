// Package join implements Join Token and Bundle (§7.2 / §22).
package join

import (
	"bytes"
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
	BootstrapArch           string   `json:"bootstrap_arch,omitempty"`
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
	return IssueTokenForArch(networkID, endpoints, caFP, cmdPubB64, bootstrapSHA256, "linux-amd64", ttl)
}

// IssueTokenForArch creates a token and a self-contained, architecture-specific
// install command that downloads Bootstrap from the controller before running it.
func IssueTokenForArch(networkID string, endpoints []string, caFP, cmdPubB64, bootstrapSHA256, arch string, ttl time.Duration) (*IssueResult, error) {
	if strings.TrimSpace(cmdPubB64) == "" {
		return nil, fmt.Errorf("join: controller command pubkey required")
	}
	if len(endpoints) == 0 || strings.TrimSpace(endpoints[0]) == "" {
		return nil, fmt.Errorf("join: controller endpoint required")
	}
	if arch != "linux-amd64" && arch != "linux-arm64" {
		return nil, fmt.Errorf("join: unsupported bootstrap arch %q", arch)
	}
	bootstrapSHA256 = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(bootstrapSHA256), "sha256:"), "SHA256:")
	if len(bootstrapSHA256) != 64 {
		return nil, fmt.Errorf("join: bootstrap sha256 required")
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
		BootstrapArch: arch, Nonce: hex.EncodeToString(nonce),
	}
	bundleJSON, err := json.Marshal(b)
	if err != nil {
		return nil, err
	}
	b64 := base64.RawURLEncoding.EncodeToString(bundleJSON)
	var bootstrapURLs []string
	for _, endpoint := range endpoints {
		bootstrapURLs = append(bootstrapURLs, shellQuote(strings.TrimRight(endpoint, "/")+"/bootstrap/"+arch))
	}
	cmd := fmt.Sprintf(
		"(set -eu; tmp=$(mktemp /tmp/wiremesh-bootstrap.XXXXXX); trap 'rm -f \"$tmp\"' EXIT; "+
			"downloaded=false; for url in %s; do if curl -kfsSL --proto '=https' \"$url\" -o \"$tmp\"; then downloaded=true; break; fi; done; $downloaded; "+
			"printf '%%s  %%s\\n' %s \"$tmp\" | sha256sum -c -; chmod 700 \"$tmp\"; "+
			"if [ \"$(id -u)\" -eq 0 ]; then printf '%%s' %s | \"$tmp\" node-install --data-dir /var/lib/wiremesh; "+
			"else printf '%%s' %s | sudo \"$tmp\" node-install --data-dir /var/lib/wiremesh; fi)",
		strings.Join(bootstrapURLs, " "), shellQuote(bootstrapSHA256), shellQuote(b64), shellQuote(b64),
	)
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

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

// HashToken returns sha256 hex of the raw join token for DB storage (§22).
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// ParseBundleJSON accepts raw JSON or base64url-wrapped JSON from install pipe.
func ParseBundleJSON(raw []byte) (*Bundle, error) {
	raw = bytes.TrimSpace(raw)
	s := string(raw)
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
