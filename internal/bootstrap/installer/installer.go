// Package installer implements anylink-bootstrap install/claim (§11.4).
package installer

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"anylink/internal/controller/provisioning"
	"anylink/internal/dataplane/wgdevice"
)

// Bundle is the Join Bundle JSON (§9.2).
type Bundle struct {
	BundleVersion                      int            `json:"bundle_version"`
	NetworkID                          string         `json:"network_id"`
	Ticket                             string         `json:"ticket"`
	ControllerCommandPubkey            string         `json:"controller_command_pubkey"`
	ControllerCommandPubkeyFingerprint string         `json:"controller_command_pubkey_fingerprint"`
	NetworkCACert                      string         `json:"network_ca_cert"`
	NetworkCAFingerprint               string         `json:"network_ca_fingerprint"`
	ListenerTLSSPKIPin                 string         `json:"listener_tls_spki_pin"`
	NodeName                           string         `json:"node_name"`
	BootstrapAssets                    map[string]any `json:"bootstrap_assets"`
	MgmtBaseURL                        string         `json:"mgmt_base_url"`
}

// InstallState is persisted as install.json.
type InstallState struct {
	State          string `json:"state"`
	JTI            string `json:"jti"`
	Nonce          string `json:"nonce"`
	KeyFingerprint string `json:"key_fingerprint"`
	WGPublicHex    string `json:"wg_public_key,omitempty"`
	PendingNodeID  uint64 `json:"pending_node_id,omitempty"`
	NetworkID      string `json:"network_id"`
	MgmtBaseURL    string `json:"mgmt_base_url"`
	SPKIPin        string `json:"listener_tls_spki_pin"`
	UpdatedAt      int64  `json:"updated_at"`
}

// Config configures install from stdin bundle.
type Config struct {
	DataDir string
	Stdin   io.Reader
	Stdout  io.Writer
	// HTTPClient optional; when nil, SPKI-pinned client is built from bundle.
	HTTPClient *http.Client
}

// Install reads a Join Bundle from stdin, verifies trust, claims, and writes state.
func Install(cfg Config) error {
	if cfg.DataDir == "" {
		return errors.New("bootstrap: --data-dir required")
	}
	if cfg.Stdin == nil {
		cfg.Stdin = os.Stdin
	}
	raw, err := io.ReadAll(io.LimitReader(cfg.Stdin, 1<<20))
	if err != nil {
		return err
	}
	raw = []byte(strings.TrimSpace(string(raw)))
	// Accept raw JSON or base64url-encoded JSON (install_command pipe).
	bundleJSON := raw
	if decoded, err := base64.RawURLEncoding.DecodeString(string(raw)); err == nil && len(decoded) > 0 && decoded[0] == '{' {
		bundleJSON = decoded
	}
	var b Bundle
	if err := json.Unmarshal(bundleJSON, &b); err != nil {
		return fmt.Errorf("bootstrap: bad bundle: %w", err)
	}
	if err := verifyBundle(&b); err != nil {
		return err
	}
	ticketRaw, err := base64.RawURLEncoding.DecodeString(b.Ticket)
	if err != nil {
		return fmt.Errorf("bootstrap: bad ticket encoding: %w", err)
	}
	pubBytes, err := base64.RawURLEncoding.DecodeString(b.ControllerCommandPubkey)
	if err != nil || len(pubBytes) != ed25519.PublicKeySize {
		return errors.New("bootstrap: bad controller pubkey")
	}
	pub := ed25519.PublicKey(pubBytes)
	ticket, err := provisioning.VerifyTicket(pub, ticketRaw)
	if err != nil {
		return err
	}
	if ticket.NetworkID != b.NetworkID {
		return errors.New("bootstrap: ticket network_id mismatch")
	}

	if err := os.MkdirAll(filepath.Join(cfg.DataDir, "keys"), 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(cfg.DataDir, "downloads"), 0o700); err != nil {
		return err
	}
	// Persist raw bundle once for crash recovery; not for logging.
	if err := writeFile0700(filepath.Join(cfg.DataDir, "join-bundle.bin"), bundleJSON); err != nil {
		return err
	}

	stPath := filepath.Join(cfg.DataDir, "install.json")
	st, err := loadOrCreateState(stPath, ticket, &b, cfg.DataDir)
	if err != nil {
		return err
	}
	if st.State == "committed" {
		return nil
	}
	client := cfg.HTTPClient
	if client == nil {
		client = pinnedHTTPClient(b.ListenerTLSSPKIPin)
	}
	claimURL := strings.TrimRight(b.MgmtBaseURL, "/") + "/join/claim"
	body, _ := json.Marshal(map[string]string{
		"jti": st.JTI, "nonce": st.Nonce, "key_fingerprint": st.KeyFingerprint,
		"wg_public_key": st.WGPublicHex, "node_name": b.NodeName,
	})
	req, err := http.NewRequest(http.MethodPost, claimURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		_ = writeState(stPath, failedState(st, err))
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("bootstrap: claim status %d: %s", resp.StatusCode, string(respBody))
		_ = writeState(stPath, failedState(st, err))
		return err
	}
	var sess struct {
		JTI           string `json:"jti"`
		PendingNodeID uint64 `json:"pending_node_id"`
		State         string `json:"state"`
	}
	if err := json.Unmarshal(respBody, &sess); err != nil {
		return err
	}
	st.State = "claimed"
	st.PendingNodeID = sess.PendingNodeID
	st.UpdatedAt = time.Now().Unix()
	if err := writeState(stPath, st); err != nil {
		return err
	}

	// Control-hosted listener: request Ready (server stubs PREPARED).
	readyURL := strings.TrimRight(b.MgmtBaseURL, "/") + "/join/ready"
	readyBody, _ := json.Marshal(map[string]string{"jti": st.JTI})
	readyReq, err := http.NewRequest(http.MethodPost, readyURL, bytes.NewReader(readyBody))
	if err != nil {
		return err
	}
	readyReq.Header.Set("Content-Type", "application/json")
	readyResp, err := client.Do(readyReq)
	if err != nil {
		_ = writeState(stPath, failedState(st, err))
		return err
	}
	defer func() { _ = readyResp.Body.Close() }()
	readyRaw, _ := io.ReadAll(io.LimitReader(readyResp.Body, 1<<20))
	if readyResp.StatusCode != http.StatusOK {
		err := fmt.Errorf("bootstrap: ready status %d: %s", readyResp.StatusCode, string(readyRaw))
		_ = writeState(stPath, failedState(st, err))
		return err
	}
	if err := writeFile0700(filepath.Join(cfg.DataDir, "ready.json"), readyRaw); err != nil {
		return err
	}
	var ready map[string]any
	_ = json.Unmarshal(readyRaw, &ready)
	if cert, ok := ready["node_cert_pem"].(string); ok && cert != "" {
		if err := writeFile0700(filepath.Join(cfg.DataDir, "keys", "node.crt.pem"), []byte(cert)); err != nil {
			return err
		}
	}
	st.State = "ready_received"
	st.UpdatedAt = time.Now().Unix()
	if err := writeState(stPath, st); err != nil {
		return err
	}
	if cfg.Stdout != nil {
		_, _ = fmt.Fprintf(cfg.Stdout, "ready node_id=%v overlay=%v\n", ready["node_id"], ready["overlay_ip"])
	}
	return nil
}

func verifyBundle(b *Bundle) error {
	if b.BundleVersion != 1 {
		return errors.New("bootstrap: unsupported bundle_version")
	}
	if b.NetworkID == "" || b.Ticket == "" || b.MgmtBaseURL == "" || b.ListenerTLSSPKIPin == "" {
		return errors.New("bootstrap: incomplete bundle")
	}
	pubBytes, err := base64.RawURLEncoding.DecodeString(b.ControllerCommandPubkey)
	if err != nil {
		return errors.New("bootstrap: bad pubkey")
	}
	sum := sha256.Sum256(pubBytes)
	want := "sha256:" + hex.EncodeToString(sum[:])
	if want != b.ControllerCommandPubkeyFingerprint {
		return errors.New("bootstrap: pubkey fingerprint mismatch")
	}
	caDER, err := base64.StdEncoding.DecodeString(b.NetworkCACert)
	if err != nil {
		return errors.New("bootstrap: bad ca encoding")
	}
	caSum := sha256.Sum256(caDER)
	if "sha256:"+hex.EncodeToString(caSum[:]) != b.NetworkCAFingerprint {
		return errors.New("bootstrap: ca fingerprint mismatch")
	}
	return nil
}

func loadOrCreateState(path string, ticket *provisioning.Ticket, b *Bundle, dataDir string) (*InstallState, error) {
	if raw, err := os.ReadFile(path); err == nil {
		var st InstallState
		if err := json.Unmarshal(raw, &st); err != nil {
			return nil, err
		}
		if st.JTI != "" && st.JTI != ticket.JTI {
			return nil, errors.New("bootstrap: install.json jti mismatch")
		}
		if st.Nonce != "" && st.KeyFingerprint != "" {
			if st.WGPublicHex == "" {
				if b, err := os.ReadFile(filepath.Join(dataDir, "keys", "wg_public.key")); err == nil {
					st.WGPublicHex = strings.TrimSpace(string(b))
				}
			}
			return &st, nil
		}
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	if err := writeFile0700(filepath.Join(dataDir, "keys", "node_sign_private.key"), []byte(hex.EncodeToString(priv))); err != nil {
		return nil, err
	}
	wgKP, err := wgdevice.GenerateKeyPair()
	if err != nil {
		return nil, err
	}
	if err := writeFile0700(filepath.Join(dataDir, "keys", "wg_private.key"), []byte(wgKP.PrivateHex)); err != nil {
		return nil, err
	}
	if err := writeFile0700(filepath.Join(dataDir, "keys", "wg_public.key"), []byte(wgKP.PublicHex)); err != nil {
		return nil, err
	}
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	fpSum := sha256.Sum256(pub)
	st := &InstallState{
		State: "keys_generated", JTI: ticket.JTI,
		Nonce: hex.EncodeToString(nonce), KeyFingerprint: "sha256:" + hex.EncodeToString(fpSum[:]),
		WGPublicHex: wgKP.PublicHex,
		NetworkID:   b.NetworkID, MgmtBaseURL: b.MgmtBaseURL, SPKIPin: b.ListenerTLSSPKIPin,
		UpdatedAt: time.Now().Unix(),
	}
	if err := writeState(path, st); err != nil {
		return nil, err
	}
	return st, nil
}

func failedState(st *InstallState, err error) *InstallState {
	cp := *st
	cp.State = "failed"
	cp.UpdatedAt = time.Now().Unix()
	_ = err
	return &cp
}

func writeState(path string, st *InstallState) error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeFile0700(path, b)
}

func writeFile0700(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func pinnedHTTPClient(spkiPin string) *http.Client {
	return &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				MinVersion:         tls.VersionTLS13,
				NextProtos:         []string{"http/1.1"},
				InsecureSkipVerify: true, //nolint:gosec // SPKI pin is the sole trust anchor (§9.2)
				VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
					if len(rawCerts) == 0 {
						return errors.New("bootstrap: empty peer cert")
					}
					cert, err := x509.ParseCertificate(rawCerts[0])
					if err != nil {
						return err
					}
					sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
					got := "sha256//" + base64.StdEncoding.EncodeToString(sum[:])
					return provisioning.VerifySPKIPin(spkiPin, got)
				},
			},
		},
	}
}
