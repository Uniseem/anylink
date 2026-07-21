// Package control implements anylink control init/run for the management plane (§10 / §30.1).
// Dataplane TUN/WG is out of scope for this wiring milestone.
package control

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"anylink/internal/controller/snapshot"
	"anylink/internal/storage/sqlite"
	"anylink/internal/uiapi"
)

const (
	DefaultDataDir = "/var/lib/anylink"
	ControllerID   = 1
)

var (
	ErrAlreadyInitialized = errors.New("control: already initialized")
	ErrNotInitialized     = errors.New("control: not initialized")
	ErrClockOutOfRange    = errors.New("clock_out_of_range")
	ErrWeakPassword       = errors.New("control: admin password too weak")
)

// InitConfig holds §10.2 initialization parameters (flags, not interactive prompts).
type InitConfig struct {
	DataDir string

	EndpointHost string
	WGPort       int
	MgmtPort     int
	ListenWG     int
	ListenMgmt   int

	NetworkName   string
	AdminPassword string

	OverlayCIDR   string
	TransportCIDR string
	OverlayMTU    int
	MaxNodes      int

	UIAllowlist  []string // CIDRs
	TrustedProxy []string // CIDRs

	WriteSystemdUnit bool
	SystemdUnitPath  string
	BinaryPath       string // for ExecStart; empty → "anylink"
}

// ControlJSON is persisted runtime config for control run.
type ControlJSON struct {
	NetworkID     string   `json:"network_id"`
	NetworkName   string   `json:"network_name"`
	EndpointHost  string   `json:"endpoint_host"`
	WGPort        int      `json:"wg_port"`
	MgmtPort      int      `json:"mgmt_port"`
	ListenWG      int      `json:"listen_wg"`
	ListenMgmt    int      `json:"listen_mgmt"`
	OverlayCIDR   string   `json:"overlay_cidr"`
	TransportCIDR string   `json:"transport_cidr"`
	OverlayMTU    int      `json:"overlay_mtu"`
	MaxNodes      int      `json:"max_nodes"`
	UIAllowlist   []string `json:"ui_allowlist"`
	TrustedProxy  []string `json:"trusted_proxy"`
	OverlayIP     string   `json:"overlay_ip"`
	TransportIP   string   `json:"transport_ip"`
}

// Init creates the control-node data directory, identity, DB, and optional unit (§10.3).
func Init(cfg InitConfig) error {
	if cfg.DataDir == "" {
		cfg.DataDir = DefaultDataDir
	}
	if cfg.OverlayMTU <= 0 {
		cfg.OverlayMTU = 1280
	}
	if cfg.MaxNodes <= 0 {
		cfg.MaxNodes = 200
	}
	if err := validateInit(cfg); err != nil {
		return err
	}
	root := cfg.DataDir
	dbPath := filepath.Join(root, "control.db")
	if _, err := os.Stat(filepath.Join(root, "identity", "control.json")); err == nil {
		return ErrAlreadyInitialized
	}
	if _, err := os.Stat(dbPath); err == nil {
		// DB exists — open and check epoch 0.
		db, err := sqlite.Open(dbPath)
		if err == nil {
			var n int
			_ = db.SQL.QueryRow(`SELECT COUNT(*) FROM epochs WHERE epoch=0`).Scan(&n)
			_ = db.Close()
			if n > 0 {
				return ErrAlreadyInitialized
			}
		}
	}

	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	for _, d := range []string{"identity", "cache", "db-backups", "config", "logs"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o700); err != nil {
			return err
		}
	}

	networkID := uuid.NewString()
	overlayPref := netip.MustParsePrefix(cfg.OverlayCIDR)
	transportPref := netip.MustParsePrefix(cfg.TransportCIDR)
	overlayIP := firstHost(overlayPref)
	transportIP := firstHost(transportPref)

	adminHash, err := uiapi.HashPassword(cfg.AdminPassword)
	if err != nil {
		return err
	}
	hashBytes, err := adminHash.MarshalFile()
	if err != nil {
		return err
	}
	if err := writeFile0600(filepath.Join(root, "identity", "admin_password.json"), hashBytes); err != nil {
		return err
	}

	caCertPEM, caKeyPEM, leafCertPEM, leafKeyPEM, serial, err := generateNetworkTLS(networkID, ControllerID)
	if err != nil {
		return err
	}
	if err := writeFile0600(filepath.Join(root, "identity", "ca.crt.pem"), caCertPEM); err != nil {
		return err
	}
	if err := writeFile0600(filepath.Join(root, "identity", "ca.key.pem"), caKeyPEM); err != nil {
		return err
	}
	if err := writeFile0600(filepath.Join(root, "identity", "control.crt.pem"), leafCertPEM); err != nil {
		return err
	}
	if err := writeFile0600(filepath.Join(root, "identity", "control.key.pem"), leafKeyPEM); err != nil {
		return err
	}

	wgPub, wgPriv, err := randomKeyPairHex()
	if err != nil {
		return err
	}
	signPub, signPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	if err := writeFile0600(filepath.Join(root, "identity", "wg_private.key"), []byte(wgPriv)); err != nil {
		return err
	}
	if err := writeFile0600(filepath.Join(root, "identity", "sign_private.key"), []byte(hex.EncodeToString(signPriv))); err != nil {
		return err
	}

	cj := ControlJSON{
		NetworkID: networkID, NetworkName: cfg.NetworkName,
		EndpointHost: cfg.EndpointHost, WGPort: cfg.WGPort, MgmtPort: cfg.MgmtPort,
		ListenWG: cfg.ListenWG, ListenMgmt: cfg.ListenMgmt,
		OverlayCIDR: cfg.OverlayCIDR, TransportCIDR: cfg.TransportCIDR, OverlayMTU: cfg.OverlayMTU,
		MaxNodes: cfg.MaxNodes, UIAllowlist: cfg.UIAllowlist, TrustedProxy: cfg.TrustedProxy,
		OverlayIP: overlayIP.String(), TransportIP: transportIP.String(),
	}
	if len(cj.UIAllowlist) == 0 {
		cj.UIAllowlist = []string{"127.0.0.1/32", "::1/128"}
	}
	cjBytes, err := json.MarshalIndent(cj, "", "  ")
	if err != nil {
		return err
	}
	if err := writeFile0600(filepath.Join(root, "identity", "control.json"), cjBytes); err != nil {
		return err
	}

	db, err := sqlite.Open(dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	now := time.Now().Unix()
	arch := "amd64"
	tx, err := db.SQL.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.Exec(`INSERT INTO nodes(
		name, name_key, wg_pubkey, sign_pubkey, tls_cert, cert_serial,
		wg_port, mgmt_port, architecture, control_parent_id, control_link_id,
		lifecycle_state, agent_version, desired_config_version, created_at, last_seen_at
	) VALUES(?,?,?,?,?,?,?,?,?,NULL,NULL,'active','',1,?,?)`,
		cfg.NetworkName+"-controller", strings.ToLower(cfg.NetworkName+"-controller"),
		wgPub, hex.EncodeToString(signPub), string(leafCertPEM), serial,
		cfg.ListenWG, cfg.ListenMgmt, arch, now, now,
	)
	if err != nil {
		return fmt.Errorf("control: insert node: %w", err)
	}
	nid, err := res.LastInsertId()
	if err != nil || nid != ControllerID {
		return fmt.Errorf("control: expected controller node id %d got %d", ControllerID, nid)
	}
	if _, err := tx.Exec(`INSERT INTO address_allocations(node_id, overlay_ip, transport_ip, state, allocated_at)
		VALUES(?,?,?,'allocated',?)`, ControllerID, overlayIP.String(), transportIP.String(), now); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}

	st := &snapshot.Store{DB: db}
	if err := st.InitializeNetwork(networkID, cfg.OverlayCIDR, cfg.TransportCIDR, cfg.OverlayMTU, snapshot.NodeRef{
		ID: ControllerID, OverlayIP: overlayIP.String(), TransportIP: transportIP.String(), ConfigVersion: 1,
	}); err != nil {
		return err
	}

	if cfg.WriteSystemdUnit {
		path := cfg.SystemdUnitPath
		if path == "" {
			path = "/etc/systemd/system/anylink-control.service"
		}
		bin := cfg.BinaryPath
		if bin == "" {
			bin = "anylink"
		}
		unit := SystemdUnit(bin, root)
		if err := os.WriteFile(path, []byte(unit), 0o644); err != nil {
			return fmt.Errorf("control: write systemd unit: %w", err)
		}
	}
	return nil
}

func validateInit(cfg InitConfig) error {
	if cfg.AdminPassword == "" {
		return errors.New("control: --admin-password required")
	}
	if len(cfg.AdminPassword) < 12 {
		return ErrWeakPassword
	}
	if cfg.EndpointHost == "" || cfg.NetworkName == "" {
		return errors.New("control: --endpoint-host and --network-name required")
	}
	for _, p := range []int{cfg.WGPort, cfg.MgmtPort, cfg.ListenWG, cfg.ListenMgmt} {
		if p < 1 || p > 65535 {
			return errors.New("control: invalid port")
		}
	}
	op, err := netip.ParsePrefix(cfg.OverlayCIDR)
	if err != nil {
		return fmt.Errorf("control: overlay-cidr: %w", err)
	}
	tp, err := netip.ParsePrefix(cfg.TransportCIDR)
	if err != nil {
		return fmt.Errorf("control: transport-cidr: %w", err)
	}
	if op.Overlaps(tp) {
		return errors.New("control: overlay and transport CIDRs overlap")
	}
	if cfg.OverlayMTU <= 0 {
		return errors.New("control: overlay-mtu required")
	}
	if cfg.MaxNodes <= 0 {
		return errors.New("control: max-nodes required")
	}
	now := time.Now()
	if now.Year() < 2020 || now.Year() > 2100 {
		return ErrClockOutOfRange
	}
	return nil
}

func firstHost(p netip.Prefix) netip.Addr {
	addr := p.Addr()
	if addr.Is4() {
		a := addr.As4()
		// .0 network; use .1 as first host when prefix allows.
		if p.Bits() <= 24 {
			a[3] = 1
			return netip.AddrFrom4(a)
		}
	}
	next := addr.Next()
	if next.IsValid() && p.Contains(next) {
		return next
	}
	return addr
}

func writeFile0600(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

func randomKeyPairHex() (pubHex, privHex string, err error) {
	priv := make([]byte, 32)
	if _, err = rand.Read(priv); err != nil {
		return "", "", err
	}
	// Store opaque 32-byte private; public is SHA-less placeholder for DB uniqueness —
	// WireGuard Curve25519 derivation happens when dataplane is wired. For init we keep
	// a second random 32 as "public" identity material unique in DB.
	pub := make([]byte, 32)
	if _, err = rand.Read(pub); err != nil {
		return "", "", err
	}
	return hex.EncodeToString(pub), hex.EncodeToString(priv), nil
}

func generateNetworkTLS(networkID string, nodeID uint64) (caCertPEM, caKeyPEM, leafCertPEM, leafKeyPEM []byte, serial string, err error) {
	caKey, err := generateECDSA()
	if err != nil {
		return nil, nil, nil, nil, "", err
	}
	leafKey, err := generateECDSA()
	if err != nil {
		return nil, nil, nil, nil, "", err
	}
	now := time.Now().UTC()
	if now.Year() < 2020 {
		return nil, nil, nil, nil, "", ErrClockOutOfRange
	}
	serialN, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, nil, nil, nil, "", err
	}
	caTmpl := &x509.Certificate{
		SerialNumber:          serialN,
		Subject:               pkix.Name{CommonName: "Anylink Network CA", Organization: []string{"anylink"}},
		NotBefore:             now.Add(-1 * time.Hour),
		NotAfter:              now.Add(10 * 365 * 24 * time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		MaxPathLen:            1,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, publicOf(caKey), caKey)
	if err != nil {
		return nil, nil, nil, nil, "", err
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		return nil, nil, nil, nil, "", err
	}

	leafSerial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, nil, nil, nil, "", err
	}
	uri, err := url.Parse(fmt.Sprintf("spiffe://anylink/%s/node/%d", networkID, nodeID))
	if err != nil {
		return nil, nil, nil, nil, "", err
	}
	leafTmpl := &x509.Certificate{
		SerialNumber: leafSerial,
		Subject:      pkix.Name{CommonName: fmt.Sprintf("anylink-node-%d", nodeID)},
		NotBefore:    now.Add(-1 * time.Hour),
		NotAfter:     now.Add(2 * 365 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		URIs:         []*url.URL{uri},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, caCert, publicOf(leafKey), caKey)
	if err != nil {
		return nil, nil, nil, nil, "", err
	}

	caCertPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	caKeyPEM, err = marshalPrivate(caKey)
	if err != nil {
		return nil, nil, nil, nil, "", err
	}
	leafCertPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER})
	leafKeyPEM, err = marshalPrivate(leafKey)
	if err != nil {
		return nil, nil, nil, nil, "", err
	}
	serial = leafSerial.Text(16)
	return caCertPEM, caKeyPEM, leafCertPEM, leafKeyPEM, serial, nil
}

// LoadControlJSON reads identity/control.json.
func LoadControlJSON(root string) (*ControlJSON, error) {
	b, err := os.ReadFile(filepath.Join(root, "identity", "control.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNotInitialized
		}
		return nil, err
	}
	var c ControlJSON
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

// LoadAdminHash reads identity/admin_password.json.
func LoadAdminHash(root string) (uiapi.PasswordHash, error) {
	b, err := os.ReadFile(filepath.Join(root, "identity", "admin_password.json"))
	if err != nil {
		return uiapi.PasswordHash{}, err
	}
	return uiapi.UnmarshalPasswordHashFile(b)
}
