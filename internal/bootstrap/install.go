package bootstrap

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/curve25519"

	"github.com/FengYuchen1314/anylink/internal/join"
)

const DefaultDataDir = "/var/lib/wiremesh"

// InstallConfig runs node-install (§7.3 steps 1–7; agent/systemd deferred to T04).
type InstallConfig struct {
	DataDir  string
	Bundle   []byte
	NodeName string
}

// InstallResult is persisted node identity after successful register.
type InstallResult struct {
	NodeID        string `json:"node_id"`
	TransportIP   string `json:"transport_ip"`
	NetworkID     string `json:"network_id"`
	ControllerURL string `json:"controller_url"`
	State         string `json:"state"`
}

// NodeInstall validates bundle, registers with controller, writes local state.
func NodeInstall(cfg InstallConfig) (*InstallResult, error) {
	root := cfg.DataDir
	if root == "" {
		root = DefaultDataDir
	}
	bundle, err := join.ParseBundleJSON(cfg.Bundle)
	if err != nil {
		return nil, err
	}
	exp, err := time.Parse(time.RFC3339, bundle.ExpiresAt)
	if err != nil {
		return nil, fmt.Errorf("bootstrap: bad expires_at")
	}
	if time.Now().UTC().After(exp) {
		return nil, fmt.Errorf("bootstrap: join token expired")
	}
	endpoint := pickEndpoint(bundle.ControllerEndpoints)
	if endpoint == "" {
		return nil, fmt.Errorf("bootstrap: no controller endpoint")
	}
	if err := verifyBootstrapSHA(endpoint, bundle.ControllerCAFingerprint, bundle.BootstrapSHA256); err != nil {
		return nil, err
	}
	wgPriv, wgPubHex, err := generateWGKeypair()
	if err != nil {
		return nil, err
	}
	csrPEM, agentKey, err := generateAgentCSR("wiremesh-node")
	if err != nil {
		return nil, err
	}
	resp, err := postRegister(endpoint, bundle, cfg.NodeName, wgPubHex, csrPEM)
	if err != nil {
		return nil, err
	}
	if err := persistState(root, bundle, wgPriv, wgPubHex, agentKey, csrPEM, resp); err != nil {
		return nil, err
	}
	return &InstallResult{
		NodeID: resp.NodeID, TransportIP: resp.TransportIP,
		NetworkID: bundle.NetworkID, ControllerURL: endpoint, State: resp.State,
	}, nil
}

type registerResponse struct {
	NodeID       string `json:"node_id"`
	TransportIP  string `json:"transport_ip"`
	NodeCertPEM  string `json:"node_cert_pem"`
	NetworkCAPEM string `json:"network_ca_pem"`
	State        string `json:"state"`
}

func pickEndpoint(urls []string) string {
	if len(urls) == 0 {
		return ""
	}
	return urls[0]
}

func verifyBootstrapSHA(baseURL, caFP, wantSHA string) error {
	client := &http.Client{
		Timeout:   30 * time.Second,
		Transport: &http.Transport{TLSClientConfig: tlsConfigPin(caFP)},
	}
	resp, err := client.Get(strings.TrimRight(baseURL, "/") + "/bootstrap/linux-amd64")
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("bootstrap: asset http %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return err
	}
	sum := sha256.Sum256(body)
	got := hex.EncodeToString(sum[:])
	want := strings.TrimPrefix(strings.TrimPrefix(wantSHA, "sha256:"), "SHA256:")
	if got != want {
		return fmt.Errorf("bootstrap: bootstrap sha256 mismatch")
	}
	return nil
}

func tlsConfigPin(fingerprint string) *tls.Config {
	want := strings.TrimPrefix(strings.TrimPrefix(fingerprint, "sha256:"), "SHA256:")
	return &tls.Config{
		MinVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true, //nolint:gosec // pinned via VerifyPeerCertificate
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			for _, der := range rawCerts {
				sum := sha256.Sum256(der)
				got := hex.EncodeToString(sum[:])
				if strings.EqualFold(got, want) {
					return nil
				}
			}
			return fmt.Errorf("bootstrap: ca fingerprint mismatch")
		},
	}
}

func generateWGKeypair() (privHex, pubHex string, err error) {
	priv := make([]byte, 32)
	if _, err = rand.Read(priv); err != nil {
		return "", "", err
	}
	priv[0] &^= 7
	priv[31] &^= 128
	priv[31] |= 64
	var pub [32]byte
	curve25519.ScalarBaseMult(&pub, (*[32]byte)(priv))
	return hex.EncodeToString(priv), hex.EncodeToString(pub[:]), nil
}

func generateAgentCSR(cn string) (csrPEM string, key *ecdsa.PrivateKey, err error) {
	key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", nil, err
	}
	tmpl := x509.CertificateRequest{Subject: pkix.Name{CommonName: cn}}
	csrDER, err := x509.CreateCertificateRequest(rand.Reader, &tmpl, key)
	if err != nil {
		return "", nil, err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER})), key, nil
}

func postRegister(baseURL string, b *join.Bundle, name, wgPub, csrPEM string) (*registerResponse, error) {
	body, _ := json.Marshal(map[string]any{
		"join_token": b.JoinToken, "nonce": b.Nonce, "node_name": name,
		"wg_public_key": wgPub, "wg_listen_port": 51820, "csr_pem": csrPEM,
	})
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(baseURL, "/")+"/api/v1/agent/register", strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{
		Timeout:   30 * time.Second,
		Transport: &http.Transport{TLSClientConfig: tlsConfigPin(b.ControllerCAFingerprint)},
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("bootstrap: register http %d: %s", resp.StatusCode, string(raw))
	}
	var out registerResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if out.NodeID == "" || out.TransportIP == "" {
		return nil, fmt.Errorf("bootstrap: incomplete register response")
	}
	return &out, nil
}

func persistState(root string, b *join.Bundle, wgPriv, wgPub string, agentKey *ecdsa.PrivateKey, csrPEM string, resp *registerResponse) error {
	for _, d := range []string{"identity", "cache", "logs"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o700); err != nil {
			return err
		}
	}
	agentKeyDER, err := x509.MarshalECPrivateKey(agentKey)
	if err != nil {
		return err
	}
	files := map[string][]byte{
		filepath.Join(root, "identity", "node.json"): mustJSON(map[string]any{
			"node_id": resp.NodeID, "network_id": b.NetworkID,
			"transport_ip": resp.TransportIP, "state": resp.State,
		}),
		filepath.Join(root, "identity", "wg.key"):           []byte(wgPriv),
		filepath.Join(root, "identity", "wg.pub"):           []byte(wgPub),
		filepath.Join(root, "identity", "node.crt.pem"):     []byte(resp.NodeCertPEM),
		filepath.Join(root, "identity", "network.ca.pem"):   []byte(resp.NetworkCAPEM),
		filepath.Join(root, "identity", "agent.key.pem"):    pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: agentKeyDER}),
		filepath.Join(root, "identity", "register.csr.pem"): []byte(csrPEM),
	}
	for p, data := range files {
		if err := os.WriteFile(p, data, 0o600); err != nil {
			return err
		}
	}
	return nil
}

func mustJSON(v any) []byte {
	b, _ := json.MarshalIndent(v, "", "  ")
	return b
}
