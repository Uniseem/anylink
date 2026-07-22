package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/security/password"
	"github.com/FengYuchen1314/anylink/internal/security/pki"
	"github.com/FengYuchen1314/anylink/internal/security/sign"
	"github.com/FengYuchen1314/anylink/internal/storage/repository"
	"github.com/FengYuchen1314/anylink/internal/storage/sqlite"
)

var (
	ErrAlreadyInitialized = errors.New("control: already initialized")
	ErrNotInitialized     = errors.New("control: not initialized")
)

const DefaultDataDir = "/var/lib/wiremesh-control"

const partialInitMarker = ".wiremesh-control-partial-init"

// InitConfig configures first-time controller setup (§7.1).
type InitConfig struct {
	DataDir       string
	ListenHost    string
	ListenPort    int
	PublicURL     string
	AdminPassword string
	AssetDir      string
	RequireAssets bool
	ServiceBinary string
	ServiceUser   string
	ListenAddr    string
	ProxyListen   string
}

// IdentityJSON is persisted controller metadata.
type IdentityJSON struct {
	NetworkID  string `json:"network_id"`
	ListenHost string `json:"listen_host"`
	ListenPort int    `json:"listen_port"`
	PublicURL  string `json:"public_url"`
	CreatedAt  string `json:"created_at"`
}

// Init creates data dir, CA, keys, DB, admin, bootstrap asset placeholder (§7.1).
func Init(cfg InitConfig) error {
	root := cfg.DataDir
	if root == "" {
		root = DefaultDataDir
	}
	if err := validateDataDir(root); err != nil {
		return err
	}
	if cfg.ListenPort == 0 {
		cfg.ListenPort = 8443
	}
	if cfg.AdminPassword == "" {
		return fmt.Errorf("control: admin password required")
	}
	publicURL, publicHost, publicPort, err := resolvePublicURL(cfg)
	if err != nil {
		return err
	}
	idPath := filepath.Join(root, "identity", "identity.json")
	if _, err := os.Stat(idPath); err == nil {
		return ErrAlreadyInitialized
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := preparePartialInit(root); err != nil {
		return err
	}
	for _, d := range []string{"identity", "assets", "cache", "logs"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o700); err != nil {
			return err
		}
	}
	networkID := uuid.NewString()
	mat, err := pki.GenerateNetworkCA(networkID, publicHost)
	if err != nil {
		return err
	}
	cmdKey, err := sign.GenerateKey()
	if err != nil {
		return err
	}
	adminHash, err := password.HashPassword(cfg.AdminPassword)
	if err != nil {
		return err
	}
	adminBytes, err := adminHash.MarshalFile()
	if err != nil {
		return err
	}
	if err := write0600(filepath.Join(root, "identity", "ca.crt.pem"), mat.CACertPEM); err != nil {
		return err
	}
	if err := write0600(filepath.Join(root, "identity", "ca.key.pem"), mat.CAKeyPEM); err != nil {
		return err
	}
	if err := write0600(filepath.Join(root, "identity", "control.crt.pem"), mat.LeafCertPEM); err != nil {
		return err
	}
	if err := write0600(filepath.Join(root, "identity", "control.key.pem"), mat.LeafKeyPEM); err != nil {
		return err
	}
	if err := cmdKey.Save(
		filepath.Join(root, "identity", "command_sign.key"),
		filepath.Join(root, "identity", "command_sign.pub"),
	); err != nil {
		return err
	}
	if err := write0600(filepath.Join(root, "identity", "admin.json"), adminBytes); err != nil {
		return err
	}
	if err := installReleaseAssets(cfg.AssetDir, root, cfg.RequireAssets); err != nil {
		return err
	}
	if err := writeReleaseManifest(root, cmdKey); err != nil {
		return err
	}
	db, err := sqlite.Open(filepath.Join(root, "control.db"))
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	st := repository.New(db)
	ctx := context.Background()
	if err := st.InitControllerSettings(ctx, nil, networkID); err != nil {
		return err
	}
	ep := domain.ControllerEndpoint{
		ID:     domain.ControllerEndpointID(uuid.NewString()),
		Scheme: "https", Host: publicHost, Port: uint16(publicPort),
		Priority: 10, State: domain.EndpointActivePrimary,
		CreatedAt: time.Now().UTC(),
	}
	if err := st.InsertControllerEndpoint(ctx, nil, ep); err != nil {
		return err
	}
	id := IdentityJSON{
		NetworkID: networkID, ListenHost: publicHost, ListenPort: cfg.ListenPort,
		PublicURL: publicURL, CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	idBytes, err := json.MarshalIndent(id, "", "  ")
	if err != nil {
		return err
	}
	// identity.json is the commit marker. Writing it last keeps failed installs
	// retryable instead of reporting a partially initialized controller as done.
	if err := os.Remove(filepath.Join(root, partialInitMarker)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return write0600(idPath, idBytes)
}

func validateDataDir(root string) error {
	abs, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	volumeRoot := filepath.VolumeName(abs) + string(os.PathSeparator)
	if filepath.Clean(abs) == filepath.Clean(volumeRoot) {
		return fmt.Errorf("control: data directory must not be a filesystem root")
	}
	if info, statErr := os.Lstat(abs); statErr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("control: data directory must not be a symbolic link")
		}
		if !info.IsDir() {
			return fmt.Errorf("control: data directory is not a directory")
		}
	} else if !os.IsNotExist(statErr) {
		return statErr
	}
	return nil
}

func preparePartialInit(root string) error {
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		if err := os.MkdirAll(root, 0o700); err != nil {
			return err
		}
		entries = nil
	} else if err != nil {
		return err
	}
	if len(entries) > 0 && !hasPartialInitEvidence(root) {
		return fmt.Errorf("control: refusing to initialize non-empty directory without WireMesh state: %s", root)
	}
	if len(entries) > 0 {
		if err := cleanupPartialInit(root); err != nil {
			return err
		}
	}
	return write0600(filepath.Join(root, partialInitMarker), []byte("wiremesh-control partial initialization\n"))
}

func hasPartialInitEvidence(root string) bool {
	for _, path := range []string{
		filepath.Join(root, partialInitMarker),
		filepath.Join(root, "identity", "ca.crt.pem"),
		filepath.Join(root, "identity", "ca.key.pem"),
		filepath.Join(root, "identity", "control.crt.pem"),
		filepath.Join(root, "identity", "command_sign.key"),
		filepath.Join(root, "systemd", controlSystemdUnit),
	} {
		if _, err := os.Lstat(path); err == nil {
			return true
		}
	}
	return false
}

func cleanupPartialInit(root string) error {
	for _, path := range []string{
		filepath.Join(root, "identity"),
		filepath.Join(root, "assets"),
		filepath.Join(root, "systemd"),
		filepath.Join(root, "control.db"),
		filepath.Join(root, "control.db-wal"),
		filepath.Join(root, "control.db-shm"),
		filepath.Join(root, partialInitMarker),
	} {
		if err := os.RemoveAll(path); err != nil {
			return fmt.Errorf("control: clean partial initialization %s: %w", path, err)
		}
	}
	return nil
}

// LoadIdentity reads identity/identity.json.
func LoadIdentity(root string) (*IdentityJSON, error) {
	b, err := os.ReadFile(filepath.Join(root, "identity", "identity.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNotInitialized
		}
		return nil, err
	}
	var id IdentityJSON
	if err := json.Unmarshal(b, &id); err != nil {
		return nil, err
	}
	if id.PublicURL == "" && id.ListenHost != "" && id.ListenPort > 0 {
		id.PublicURL = domain.ControllerEndpoint{
			Scheme: "https", Host: id.ListenHost, Port: uint16(id.ListenPort),
		}.BaseURL()
	}
	return &id, nil
}

func resolvePublicURL(cfg InitConfig) (canonical, host string, publicPort int, err error) {
	if cfg.ListenPort < 1 || cfg.ListenPort > 65535 {
		return "", "", 0, fmt.Errorf("control: listen port must be between 1 and 65535")
	}
	raw := strings.TrimSpace(cfg.PublicURL)
	explicitPublicURL := raw != ""
	if raw == "" {
		host = strings.TrimSpace(strings.Trim(cfg.ListenHost, "[]"))
		if host == "" {
			host = "localhost"
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
			return "", "", 0, fmt.Errorf("control: wildcard listen host %q is not a reachable public host; set --public-url", host)
		}
		raw = (&url.URL{Scheme: "https", Host: net.JoinHostPort(host, strconv.Itoa(cfg.ListenPort))}).String()
	}
	u, parseErr := url.Parse(raw)
	if parseErr != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", "", 0, fmt.Errorf("control: public URL must be an absolute https://host[:port] URL")
	}
	host = u.Hostname()
	if host == "" {
		return "", "", 0, fmt.Errorf("control: public URL host required")
	}
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil && ip.IsUnspecified() {
		return "", "", 0, fmt.Errorf("control: wildcard public URL host is not reachable")
	}
	portText := u.Port()
	if portText == "" {
		publicPort = 443
	} else {
		publicPort, err = strconv.Atoi(portText)
		if err != nil || publicPort < 1 || publicPort > 65535 {
			return "", "", 0, fmt.Errorf("control: public URL port must be between 1 and 65535")
		}
	}
	if err := domain.ValidateEndpoint(domain.Endpoint{Host: host, Port: uint16(publicPort)}); err != nil {
		return "", "", 0, fmt.Errorf("control: invalid public URL host: %w", err)
	}
	if explicitPublicURL && isDocumentationOrLocalPublicHost(host) {
		return "", "", 0, fmt.Errorf("control: public URL must use the real Agent-reachable IP or DNS name, not %q", host)
	}
	canonical = domain.ControllerEndpoint{Scheme: "https", Host: host, Port: uint16(publicPort)}.BaseURL()
	return canonical, host, publicPort, nil
}

var documentationPublicPrefixes = []netip.Prefix{
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("2001:db8::/32"),
}

func isDocumentationOrLocalPublicHost(host string) bool {
	trimmed := strings.Trim(strings.TrimSpace(host), "[]")
	if addr, parseErr := netip.ParseAddr(trimmed); parseErr == nil {
		if addr.IsUnspecified() || addr.IsLoopback() {
			return true
		}
		for _, prefix := range documentationPublicPrefixes {
			if prefix.Contains(addr) {
				return true
			}
		}
		return false
	}
	lower := strings.ToLower(strings.TrimSuffix(trimmed, "."))
	if lower == "localhost" || strings.HasSuffix(lower, ".localhost") {
		return true
	}
	for _, reserved := range []string{"example.com", "example.net", "example.org"} {
		if lower == reserved || strings.HasSuffix(lower, "."+reserved) {
			return true
		}
	}
	return strings.HasSuffix(lower, ".example") || strings.HasSuffix(lower, ".invalid") || strings.HasSuffix(lower, ".test")
}

// LoadAdminHash reads Argon2id admin hash.
func LoadAdminHash(root string) (password.Hash, error) {
	b, err := os.ReadFile(filepath.Join(root, "identity", "admin.json"))
	if err != nil {
		return password.Hash{}, err
	}
	return password.UnmarshalFile(b)
}

func write0600(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}
