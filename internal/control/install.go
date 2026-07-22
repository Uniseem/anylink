package control

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/FengYuchen1314/anylink/internal/security/password"
	"github.com/FengYuchen1314/anylink/internal/security/pki"
	"github.com/FengYuchen1314/anylink/internal/security/sign"
	"github.com/FengYuchen1314/anylink/internal/storage/repository"
	"github.com/FengYuchen1314/anylink/internal/storage/sqlite"
)

const controlSystemdUnit = "wiremesh-control.service"

var systemUserPattern = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,30}$`)

// Install initializes a new controller or refreshes the release assets of an
// existing controller, then writes an idempotent systemd unit template.
func Install(cfg InitConfig) error {
	root := cfg.DataDir
	if root == "" {
		root = DefaultDataDir
	}
	if err := validateDataDir(root); err != nil {
		return err
	}
	if cfg.ServiceUser != "" && !systemUserPattern.MatchString(cfg.ServiceUser) {
		return fmt.Errorf("control: invalid system service user %q", cfg.ServiceUser)
	}
	id, loadErr := LoadIdentity(root)
	existing := loadErr == nil
	switch {
	case loadErr == nil:
		if err := reconcileLegacyPublicURL(root, id, cfg); err != nil {
			return err
		}
		if err := repairLegacyControllerCertificate(root, id); err != nil {
			return err
		}
		if err := installReleaseAssets(cfg.AssetDir, root, cfg.RequireAssets); err != nil {
			return err
		}
		priv, err := sign.LoadPrivate(filepath.Join(root, "identity", "command_sign.key"))
		if err != nil {
			return err
		}
		if err := writeReleaseManifest(root, sign.KeyPair{Private: priv}); err != nil {
			return err
		}
	case errors.Is(loadErr, ErrNotInitialized):
		if err := Init(cfg); err != nil {
			return err
		}
	default:
		return loadErr
	}

	bin := cfg.ServiceBinary
	if bin == "" {
		var err error
		bin, err = os.Executable()
		if err != nil {
			bin = "/usr/local/bin/wiremesh-control"
		}
	}
	args := []string{"run", "--data-dir", root}
	if cfg.ListenAddr != "" {
		args = append(args, "--listen", cfg.ListenAddr)
	}
	if cfg.ProxyListen != "" {
		args = append(args, "--proxy-listen", cfg.ProxyListen)
	}
	execStart := systemdQuote(bin)
	for _, arg := range args {
		execStart += " " + systemdQuote(arg)
	}
	var identity string
	if cfg.ServiceUser != "" {
		identity = "User=" + cfg.ServiceUser + "\nGroup=" + cfg.ServiceUser + "\n"
	}
	unit := fmt.Sprintf(`[Unit]
Description=WireMesh Controller
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
%sExecStart=%s
Restart=on-failure
RestartSec=5
UMask=0077
NoNewPrivileges=true
PrivateTmp=true
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
AmbientCapabilities=CAP_NET_BIND_SERVICE
ProtectSystem=strict
ReadWritePaths=%s

[Install]
WantedBy=multi-user.target
`, identity, execStart, systemdQuote(root))
	dir := filepath.Join(root, "systemd")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, controlSystemdUnit), []byte(unit), 0o644); err != nil {
		return err
	}
	if existing && cfg.AdminPassword != "" {
		return replaceAdminPassword(root, cfg.AdminPassword)
	}
	return nil
}

func reconcileLegacyPublicURL(root string, id *IdentityJSON, cfg InitConfig) error {
	if cfg.PublicURL == "" {
		if ip := net.ParseIP(strings.Trim(id.ListenHost, "[]")); ip != nil && ip.IsUnspecified() {
			return fmt.Errorf("control: existing public URL %s is unreachable; rerun with WIREMESH_PUBLIC_URL=https://reachable-host:port", id.PublicURL)
		}
		return nil
	}
	canonical, host, port, err := resolvePublicURL(cfg)
	if err != nil {
		return err
	}
	if canonical == id.PublicURL {
		return nil
	}
	oldIP := net.ParseIP(strings.Trim(id.ListenHost, "[]"))
	oldURLIsReplaceable := strings.EqualFold(id.ListenHost, "localhost") ||
		(oldIP != nil && oldIP.IsUnspecified()) || isDocumentationOrLocalPublicHost(id.ListenHost)
	db, err := sqlite.Open(filepath.Join(root, "control.db"))
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	store := repository.New(db)
	if !oldURLIsReplaceable {
		nodes, listErr := store.ListLiveNodes(context.Background())
		if listErr != nil {
			return listErr
		}
		if len(nodes) != 0 {
			return fmt.Errorf("control: refusing to replace active public URL %s while %d node(s) are enrolled; add and promote it through the controller endpoint API", id.PublicURL, len(nodes))
		}
	}
	old := *id
	id.ListenHost = host
	id.PublicURL = canonical
	raw, err := json.MarshalIndent(id, "", "  ")
	if err != nil {
		return err
	}
	idPath := filepath.Join(root, "identity", "identity.json")
	if err := write0600(idPath, raw); err != nil {
		*id = old
		return err
	}
	if err := store.UpdatePrimaryControllerEndpointAddress(context.Background(), "https", host, uint16(port)); err != nil {
		*id = old
		oldRaw, _ := json.MarshalIndent(&old, "", "  ")
		_ = write0600(idPath, oldRaw)
		return err
	}
	return nil
}

func replaceAdminPassword(root, plaintext string) error {
	adminHash, err := password.HashPassword(plaintext)
	if err != nil {
		return fmt.Errorf("control: hash replacement admin password: %w", err)
	}
	raw, err := adminHash.MarshalFile()
	if err != nil {
		return fmt.Errorf("control: marshal replacement admin password: %w", err)
	}
	if err := write0600(filepath.Join(root, "identity", "admin.json"), raw); err != nil {
		return fmt.Errorf("control: replace admin password: %w", err)
	}
	return nil
}

func repairLegacyControllerCertificate(root string, id *IdentityJSON) error {
	certPEM, err := os.ReadFile(filepath.Join(root, "identity", "control.crt.pem"))
	if err != nil {
		return err
	}
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return fmt.Errorf("control: invalid controller certificate")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return err
	}
	if cert.VerifyHostname(id.ListenHost) == nil {
		return nil
	}
	caPEM, err := os.ReadFile(filepath.Join(root, "identity", "ca.crt.pem"))
	if err != nil {
		return err
	}
	caKeyPEM, err := os.ReadFile(filepath.Join(root, "identity", "ca.key.pem"))
	if err != nil {
		return err
	}
	leafPEM, leafKeyPEM, err := pki.ReissueControllerCertificate(caPEM, caKeyPEM, id.NetworkID, id.ListenHost)
	if err != nil {
		return err
	}
	if err := write0600(filepath.Join(root, "identity", "control.crt.pem"), leafPEM); err != nil {
		return err
	}
	return write0600(filepath.Join(root, "identity", "control.key.pem"), leafKeyPEM)
}

func systemdQuote(s string) string {
	// strconv.Quote produces systemd-compatible double-quoted strings for the
	// path and arguments accepted here. Percent must be doubled for specifiers.
	return strings.ReplaceAll(strconv.Quote(s), "%", "%%")
}
