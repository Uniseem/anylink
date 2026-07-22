package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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

// InitConfig configures first-time controller setup (§7.1).
type InitConfig struct {
	DataDir       string
	ListenHost    string
	ListenPort    int
	AdminPassword string
}

// IdentityJSON is persisted controller metadata.
type IdentityJSON struct {
	NetworkID  string `json:"network_id"`
	ListenHost string `json:"listen_host"`
	ListenPort int    `json:"listen_port"`
	CreatedAt  string `json:"created_at"`
}

// Init creates data dir, CA, keys, DB, admin, bootstrap asset placeholder (§7.1).
func Init(cfg InitConfig) error {
	root := cfg.DataDir
	if root == "" {
		root = DefaultDataDir
	}
	if cfg.ListenPort == 0 {
		cfg.ListenPort = 8443
	}
	if cfg.ListenHost == "" {
		cfg.ListenHost = "localhost"
	}
	if cfg.AdminPassword == "" {
		return fmt.Errorf("control: admin password required")
	}
	idPath := filepath.Join(root, "identity", "identity.json")
	if _, err := os.Stat(idPath); err == nil {
		return ErrAlreadyInitialized
	}
	for _, d := range []string{"identity", "assets", "cache", "logs"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o700); err != nil {
			return err
		}
	}
	networkID := uuid.NewString()
	mat, err := pki.GenerateNetworkCA(networkID, cfg.ListenHost)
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
	id := IdentityJSON{
		NetworkID: networkID, ListenHost: cfg.ListenHost,
		ListenPort: cfg.ListenPort, CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	idBytes, _ := json.MarshalIndent(id, "", "  ")
	if err := write0600(idPath, idBytes); err != nil {
		return err
	}
	for _, arch := range []string{"linux-amd64", "linux-arm64"} {
		p := filepath.Join(root, "assets", "wiremesh-bootstrap-"+arch)
		if err := write0700(p, []byte("wiremesh-bootstrap-placeholder\n")); err != nil {
			return err
		}
		ap := filepath.Join(root, "assets", "wiremesh-agent-"+arch)
		if err := write0700(ap, []byte("wiremesh-agent-placeholder\n")); err != nil {
			return err
		}
	}
	copyBuiltAssets(root)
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
		Scheme: "https", Host: cfg.ListenHost, Port: uint16(cfg.ListenPort),
		Priority: 10, State: domain.EndpointActivePrimary,
		CreatedAt: time.Now().UTC(),
	}
	return st.InsertControllerEndpoint(ctx, nil, ep)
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
	return &id, nil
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

func write0700(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o700)
}
