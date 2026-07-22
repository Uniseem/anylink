package bootstrap

import (
	"bytes"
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
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/curve25519"

	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/join"
	"github.com/FengYuchen1314/anylink/internal/release"
	"github.com/FengYuchen1314/anylink/internal/security/pki"
	"github.com/FengYuchen1314/anylink/internal/security/sign"
)

// AssetArch returns the release asset arch label for this binary (linux-amd64/arm64).
func AssetArch() string {
	switch runtime.GOARCH {
	case "arm64":
		return "linux-arm64"
	default:
		return "linux-amd64"
	}
}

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
	arch := AssetArch()
	if bundle.BootstrapArch != "" && bundle.BootstrapArch != arch {
		return nil, fmt.Errorf("bootstrap: bundle is for %s, running on %s", bundle.BootstrapArch, arch)
	}
	if existing, err := loadExistingIdentity(root); err == nil {
		if existing.NetworkID != bundle.NetworkID || (existing.ControllerCommandPubkey != "" && existing.ControllerCommandPubkey != bundle.ControllerCommandPubkey) {
			return nil, fmt.Errorf("bootstrap: existing node identity does not match this network")
		}
		if err := preflightNodeInstall(root); err != nil {
			return nil, err
		}
		endpoint, err := pickReachableEndpoint(bundle.ControllerEndpoints, bundle.ControllerCAFingerprint, bundle.BootstrapSHA256, arch)
		if err != nil {
			return nil, err
		}
		agentBinary, err := fetchAgent(endpoint, bundle, arch)
		if err != nil {
			return nil, err
		}
		agentPath := filepath.Join(root, "bin", "wiremesh-agent")
		if err := writeFileAtomic(agentPath, agentBinary, 0o755); err != nil {
			return nil, err
		}
		if err := InstallSystemd(root, agentPath); err != nil {
			return nil, err
		}
		if err := ActivateSystemd(root); err != nil {
			return nil, err
		}
		return &InstallResult{
			NodeID: existing.NodeID, TransportIP: existing.TransportIP,
			NetworkID: existing.NetworkID, ControllerURL: endpoint, State: existing.State,
		}, nil
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	exp, err := time.Parse(time.RFC3339, bundle.ExpiresAt)
	if err != nil {
		return nil, fmt.Errorf("bootstrap: bad expires_at")
	}
	if time.Now().UTC().After(exp) {
		return nil, fmt.Errorf("bootstrap: join token expired")
	}
	if err := preflightNodeInstall(root); err != nil {
		return nil, err
	}
	endpoint, err := pickReachableEndpoint(bundle.ControllerEndpoints, bundle.ControllerCAFingerprint, bundle.BootstrapSHA256, arch)
	if err != nil {
		return nil, err
	}
	agentBinary, err := fetchAgent(endpoint, bundle, arch)
	if err != nil {
		return nil, err
	}
	agentPath := filepath.Join(root, "bin", "wiremesh-agent")
	if err := writeFileAtomic(agentPath, agentBinary, 0o755); err != nil {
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
	if err := validateRegisterResponse(bundle, agentKey, resp); err != nil {
		return nil, err
	}
	if err := persistState(root, bundle, wgPriv, wgPubHex, agentKey, csrPEM, endpoint, resp); err != nil {
		return nil, err
	}
	if err := InstallSystemd(root, agentPath); err != nil {
		return nil, err
	}
	if err := ActivateSystemd(root); err != nil {
		return nil, err
	}
	return &InstallResult{
		NodeID: resp.NodeID, TransportIP: resp.TransportIP,
		NetworkID: bundle.NetworkID, ControllerURL: endpoint, State: resp.State,
	}, nil
}

type existingIdentity struct {
	NodeID                  string   `json:"node_id"`
	NetworkID               string   `json:"network_id"`
	TransportIP             string   `json:"transport_ip"`
	State                   string   `json:"state"`
	ControllerEndpoints     []string `json:"controller_endpoints"`
	ControllerCommandPubkey string   `json:"controller_command_pubkey"`
}

func loadExistingIdentity(root string) (*existingIdentity, error) {
	raw, err := os.ReadFile(filepath.Join(root, "identity.json"))
	if err != nil {
		return nil, err
	}
	var id existingIdentity
	if err := json.Unmarshal(raw, &id); err != nil {
		return nil, fmt.Errorf("bootstrap: invalid existing identity: %w", err)
	}
	if id.NodeID == "" || id.NetworkID == "" || id.TransportIP == "" {
		return nil, fmt.Errorf("bootstrap: incomplete existing identity")
	}
	for _, name := range []string{
		filepath.Join("keys", "agent.crt"), filepath.Join("keys", "agent.key"), filepath.Join("keys", "network.ca.pem"),
	} {
		info, err := os.Stat(filepath.Join(root, name))
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return nil, fmt.Errorf("bootstrap: existing identity is missing %s", name)
		}
	}
	return &id, nil
}

type registerResponse struct {
	NodeID              string   `json:"node_id"`
	TransportIP         string   `json:"transport_ip"`
	NodeCertPEM         string   `json:"node_cert_pem"`
	NetworkCAPEM        string   `json:"network_ca_pem"`
	ControllerEndpoints []string `json:"controller_endpoints"`
	State               string   `json:"state"`
}

func pickReachableEndpoint(urls []string, caFP, wantSHA, arch string) (string, error) {
	var failures []string
	for _, raw := range urls {
		baseURL, err := validateControllerURL(raw)
		if err != nil {
			failures = append(failures, err.Error())
			continue
		}
		if err := verifyBootstrapSHA(baseURL, caFP, wantSHA, arch); err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", baseURL, err))
			continue
		}
		return baseURL, nil
	}
	if len(failures) == 0 {
		return "", fmt.Errorf("bootstrap: no controller endpoint")
	}
	return "", fmt.Errorf("bootstrap: no usable controller endpoint: %s", strings.Join(failures, "; "))
}

func validateControllerURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("bootstrap: invalid controller HTTPS URL %q", raw)
	}
	port := 443
	if u.Port() != "" {
		port, err = strconv.Atoi(u.Port())
	}
	if err != nil || port < 1 || port > 65535 || domain.ValidateEndpoint(domain.Endpoint{Host: u.Hostname(), Port: uint16(port)}) != nil {
		return "", fmt.Errorf("bootstrap: invalid controller HTTPS URL %q", raw)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func verifyBootstrapSHA(baseURL, caFP, wantSHA, arch string) error {
	if arch == "" {
		arch = AssetArch()
	}
	client := &http.Client{
		Timeout:   30 * time.Second,
		Transport: &http.Transport{TLSClientConfig: tlsConfigPin(caFP)},
	}
	resp, err := client.Get(strings.TrimRight(baseURL, "/") + "/bootstrap/" + arch)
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
		InsecureSkipVerify: true, //nolint:gosec // verified below against the pinned CA and target hostname
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return fmt.Errorf("bootstrap: controller certificate missing")
			}
			var pinnedCA *x509.Certificate
			for _, cert := range cs.PeerCertificates {
				sum := sha256.Sum256(cert.Raw)
				got := hex.EncodeToString(sum[:])
				if strings.EqualFold(got, want) {
					pinnedCA = cert
					break
				}
			}
			if pinnedCA == nil || !pinnedCA.IsCA {
				return fmt.Errorf("bootstrap: CA fingerprint mismatch; the Agent endpoint must connect directly to the WireMesh native HTTPS/mTLS port, not a TLS-terminating UI reverse proxy or CDN")
			}
			roots := x509.NewCertPool()
			roots.AddCert(pinnedCA)
			intermediates := x509.NewCertPool()
			for _, cert := range cs.PeerCertificates[1:] {
				if !cert.Equal(pinnedCA) {
					intermediates.AddCert(cert)
				}
			}
			_, err := cs.PeerCertificates[0].Verify(x509.VerifyOptions{
				DNSName: cs.ServerName, Roots: roots, Intermediates: intermediates,
				KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
			})
			if err != nil {
				return fmt.Errorf("bootstrap: controller certificate verification: %w", err)
			}
			return nil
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

func persistState(root string, b *join.Bundle, wgPriv, wgPub string, agentKey *ecdsa.PrivateKey, csrPEM, controllerURL string, resp *registerResponse) error {
	endpoints := resp.ControllerEndpoints
	if len(endpoints) == 0 {
		endpoints = []string{controllerURL}
	}
	agentKeyDER, err := x509.MarshalECPrivateKey(agentKey)
	if err != nil {
		return err
	}
	identity := map[string]any{
		"node_id": resp.NodeID, "network_id": b.NetworkID,
		"transport_ip": resp.TransportIP, "state": resp.State,
		"controller_endpoints":      endpoints,
		"controller_command_pubkey": b.ControllerCommandPubkey,
	}
	identityBytes := mustJSON(identity)
	files := map[string][]byte{
		filepath.Join(root, "keys", "command.pub"):    []byte(b.ControllerCommandPubkey),
		filepath.Join(root, "keys", "wg.key"):         []byte(wgPriv),
		filepath.Join(root, "keys", "wg.pub"):         []byte(wgPub),
		filepath.Join(root, "keys", "agent.crt"):      []byte(resp.NodeCertPEM),
		filepath.Join(root, "keys", "network.ca.pem"): []byte(resp.NetworkCAPEM),
		filepath.Join(root, "keys", "agent.key"):      pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: agentKeyDER}),
		filepath.Join(root, "config", "active.ref"):   []byte("0"),
	}
	// Legacy paths for T03 tests.
	files[filepath.Join(root, "identity", "node.json")] = identityBytes
	files[filepath.Join(root, "identity", "wg.key")] = []byte(wgPriv)
	files[filepath.Join(root, "identity", "node.crt.pem")] = []byte(resp.NodeCertPEM)
	files[filepath.Join(root, "identity", "network.ca.pem")] = []byte(resp.NetworkCAPEM)
	files[filepath.Join(root, "identity", "agent.key.pem")] = files[filepath.Join(root, "keys", "agent.key")]
	for p, data := range files {
		if err := writeFile0600(p, data); err != nil {
			return err
		}
	}
	// identity.json is the local commit marker and is deliberately written last.
	return writeFile0600(filepath.Join(root, "identity.json"), identityBytes)
}

func prepareRoot(root string) error {
	abs, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	volumeRoot := filepath.VolumeName(abs) + string(os.PathSeparator)
	if filepath.Clean(abs) == filepath.Clean(volumeRoot) {
		return fmt.Errorf("bootstrap: data directory must not be a filesystem root")
	}
	for _, d := range []string{"keys", "bin", "config/versions", "config", "state", "cache/assets", "logs"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o700); err != nil {
			return err
		}
	}
	probe, err := os.CreateTemp(root, ".install-probe-*")
	if err != nil {
		return fmt.Errorf("bootstrap: data directory is not writable: %w", err)
	}
	name := probe.Name()
	_ = probe.Close()
	_ = os.Remove(name)
	return nil
}

func preflightNodeInstall(root string) error {
	if err := prepareRoot(root); err != nil {
		return err
	}
	if os.Getenv("WIREMESH_SKIP_SYSTEMD") == "1" {
		return nil
	}
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		return fmt.Errorf("bootstrap: node installation requires Linux root privileges")
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return fmt.Errorf("bootstrap: systemd is required: %w", err)
	}
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return fmt.Errorf("bootstrap: systemd is not running")
	}
	if _, err := exec.LookPath("nft"); err != nil {
		return fmt.Errorf("bootstrap: nftables is required: %w", err)
	}
	return nil
}

func writeFile0600(path string, data []byte) error {
	return writeFileAtomic(path, data, 0o600)
}

func mustJSON(v any) []byte {
	b, _ := json.MarshalIndent(v, "", "  ")
	return b
}

func fetchAgent(baseURL string, b *join.Bundle, arch string) ([]byte, error) {
	if arch == "" {
		arch = AssetArch()
	}
	client := &http.Client{
		Timeout:   60 * time.Second,
		Transport: &http.Transport{TLSClientConfig: tlsConfigPin(b.ControllerCAFingerprint)},
	}
	base := strings.TrimRight(baseURL, "/")
	var manifest release.Manifest
	mresp, err := client.Get(base + "/api/v1/releases/stable")
	if err != nil {
		return nil, fmt.Errorf("bootstrap: release manifest: %w", err)
	}
	defer func() { _ = mresp.Body.Close() }()
	if mresp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("bootstrap: release manifest http %d", mresp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(mresp.Body, 1<<20)).Decode(&manifest); err != nil {
		return nil, fmt.Errorf("bootstrap: invalid release manifest: %w", err)
	}
	resp, err := client.Get(base + "/assets/agent/" + arch)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("bootstrap: agent asset http %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	pub, err := sign.PublicFromBase64URL(b.ControllerCommandPubkey)
	if err != nil {
		return nil, fmt.Errorf("bootstrap: invalid controller command public key: %w", err)
	}
	if err := release.VerifyArtifact(manifest, pub, arch, body); err != nil {
		return nil, err
	}
	return body, nil
}

func validateRegisterResponse(b *join.Bundle, agentKey *ecdsa.PrivateKey, resp *registerResponse) error {
	if resp.NodeID == "" || resp.TransportIP == "" || resp.NodeCertPEM == "" || resp.NetworkCAPEM == "" {
		return fmt.Errorf("bootstrap: incomplete register response")
	}
	if !strings.EqualFold(pki.FingerprintSHA256([]byte(resp.NetworkCAPEM)), b.ControllerCAFingerprint) {
		return fmt.Errorf("bootstrap: register response CA fingerprint mismatch")
	}
	certBlock, _ := pem.Decode([]byte(resp.NodeCertPEM))
	if certBlock == nil {
		return fmt.Errorf("bootstrap: invalid node certificate")
	}
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		return err
	}
	wantPub, err := x509.MarshalPKIXPublicKey(&agentKey.PublicKey)
	if err != nil {
		return err
	}
	gotPub, err := x509.MarshalPKIXPublicKey(cert.PublicKey)
	if err != nil || !bytes.Equal(gotPub, wantPub) {
		return fmt.Errorf("bootstrap: node certificate key mismatch")
	}
	nodeID, err := pki.NodeIDFromCert(cert, b.NetworkID)
	if err != nil || nodeID != resp.NodeID {
		return fmt.Errorf("bootstrap: node certificate identity mismatch")
	}
	caBlock, _ := pem.Decode([]byte(resp.NetworkCAPEM))
	if caBlock == nil {
		return fmt.Errorf("bootstrap: invalid network CA")
	}
	caCert, err := x509.ParseCertificate(caBlock.Bytes)
	if err != nil || !caCert.IsCA {
		return fmt.Errorf("bootstrap: invalid network CA")
	}
	roots := x509.NewCertPool()
	roots.AddCert(caCert)
	if _, err := cert.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		return fmt.Errorf("bootstrap: node certificate verification: %w", err)
	}
	transport, err := netip.ParsePrefix(resp.TransportIP)
	if err != nil || !transport.Addr().Is4() || transport.Bits() != 32 || transport.String() != resp.TransportIP {
		return fmt.Errorf("bootstrap: invalid transport address")
	}
	for i, endpoint := range resp.ControllerEndpoints {
		normalized, err := validateControllerURL(endpoint)
		if err != nil {
			return err
		}
		resp.ControllerEndpoints[i] = normalized
	}
	return nil
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".wiremesh-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		_ = tmp.Close()
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	ok = true
	return nil
}
