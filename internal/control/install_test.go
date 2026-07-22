package control

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/storage/repository"
	"github.com/FengYuchen1314/anylink/internal/storage/sqlite"
)

func TestInitSeparatesPublicURLFromListenPortAndAddsIPSAN(t *testing.T) {
	root := t.TempDir()
	assets := controlTestAssets(t, "v1")
	if err := Init(InitConfig{
		DataDir: root, ListenPort: 8443, PublicURL: "https://10.20.30.10:9443",
		AdminPassword: "secret", AssetDir: assets,
	}); err != nil {
		t.Fatal(err)
	}
	id, err := LoadIdentity(root)
	if err != nil {
		t.Fatal(err)
	}
	if id.ListenPort != 8443 || id.ListenHost != "10.20.30.10" || id.PublicURL != "https://10.20.30.10:9443" {
		t.Fatalf("identity=%+v", id)
	}
	raw, err := os.ReadFile(filepath.Join(root, "identity", "control.crt.pem"))
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(raw)
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if err := cert.VerifyHostname("10.20.30.10"); err != nil {
		t.Fatalf("IP SAN not valid: %v", err)
	}
	db, err := sqlite.Open(filepath.Join(root, "control.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	eps, err := repository.New(db).ListControllerEndpoints(context.Background())
	if err != nil || len(eps) != 1 || eps[0].BaseURL() != "https://10.20.30.10:9443" {
		t.Fatalf("endpoints=%+v err=%v", eps, err)
	}
}

func TestInstallIsIdempotentAndRefreshesAssets(t *testing.T) {
	root := t.TempDir()
	cfg := InitConfig{
		DataDir: root, ListenPort: 8443, PublicURL: "https://control.mesh.internal:8443",
		AdminPassword: "secret", AssetDir: controlTestAssets(t, "v1"), RequireAssets: true,
		ServiceBinary: "/usr/local/bin/wiremesh-control", ServiceUser: "wiremesh-control",
		ListenAddr: ":8443", ProxyListen: "127.0.0.1:8080",
	}
	if err := Install(cfg); err != nil {
		t.Fatal(err)
	}
	before, _ := LoadIdentity(root)
	cfg.AdminPassword = ""
	cfg.AssetDir = controlTestAssets(t, "v2")
	if err := Install(cfg); err != nil {
		t.Fatal(err)
	}
	after, _ := LoadIdentity(root)
	if before.NetworkID != after.NetworkID {
		t.Fatalf("network identity changed: %s -> %s", before.NetworkID, after.NetworkID)
	}
	admin, err := LoadAdminHash(root)
	if err != nil || !admin.Verify("secret") {
		t.Fatalf("empty upgrade password changed admin credentials: err=%v", err)
	}
	asset, _ := os.ReadFile(filepath.Join(root, "assets", "wiremesh-agent-linux-amd64"))
	if !strings.Contains(string(asset), "v2") {
		t.Fatalf("asset not refreshed: %q", asset)
	}
	unit, _ := os.ReadFile(filepath.Join(root, "systemd", controlSystemdUnit))
	for _, want := range []string{"--listen", ":8443", "--proxy-listen", "127.0.0.1:8080", "User=wiremesh-control"} {
		if !strings.Contains(string(unit), want) {
			t.Fatalf("unit missing %q:\n%s", want, unit)
		}
	}
	if strings.Contains(string(unit), "disable-tls") {
		t.Fatalf("unsafe legacy mode leaked into unit: %s", unit)
	}
}

func TestInitCleansPartialStateBeforeRetry(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "identity"), 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(root, "identity", "ca.key.pem"), []byte("partial"), 0o600)
	_ = os.WriteFile(filepath.Join(root, "control.db"), []byte("partial"), 0o600)
	if err := Init(InitConfig{
		DataDir: root, ListenHost: "localhost", ListenPort: 8443,
		AdminPassword: "secret", AssetDir: controlTestAssets(t, "retry"),
	}); err != nil {
		t.Fatal(err)
	}
	id, err := LoadIdentity(root)
	if err != nil || id.NetworkID == "" {
		t.Fatalf("identity=%+v err=%v", id, err)
	}
}

func TestInitRefusesUnrelatedNonEmptyDirectory(t *testing.T) {
	root := t.TempDir()
	unrelated := filepath.Join(root, "assets")
	if err := os.MkdirAll(unrelated, 0o700); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(unrelated, "keep.txt")
	if err := os.WriteFile(sentinel, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := Init(InitConfig{DataDir: root, ListenHost: "localhost", ListenPort: 8443, AdminPassword: "secret"})
	if err == nil {
		t.Fatal("expected non-WireMesh directory refusal")
	}
	if got, readErr := os.ReadFile(sentinel); readErr != nil || string(got) != "keep" {
		t.Fatalf("unrelated file changed: %q err=%v", got, readErr)
	}
}

func TestInstallRepairsLegacyWildcardPublicURL(t *testing.T) {
	root := t.TempDir()
	assets := controlTestAssets(t, "legacy")
	if err := Init(InitConfig{DataDir: root, ListenHost: "localhost", ListenPort: 8443, AdminPassword: "secret", AssetDir: assets}); err != nil {
		t.Fatal(err)
	}
	id, _ := LoadIdentity(root)
	id.ListenHost = "0.0.0.0"
	id.PublicURL = "https://0.0.0.0:8443"
	raw, _ := json.MarshalIndent(id, "", "  ")
	if err := os.WriteFile(filepath.Join(root, "identity", "identity.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Open(filepath.Join(root, "control.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.New(db).UpdatePrimaryControllerEndpointAddress(context.Background(), "https", "0.0.0.0", 8443); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if err := Install(InitConfig{
		DataDir: root, ListenPort: 8443, PublicURL: "https://10.20.30.30:9443",
		AssetDir: assets, RequireAssets: true,
	}); err != nil {
		t.Fatal(err)
	}
	id, _ = LoadIdentity(root)
	if id.ListenHost != "10.20.30.30" || id.PublicURL != "https://10.20.30.30:9443" {
		t.Fatalf("identity=%+v", id)
	}
	certPEM, _ := os.ReadFile(filepath.Join(root, "identity", "control.crt.pem"))
	block, _ := pem.Decode(certPEM)
	cert, _ := x509.ParseCertificate(block.Bytes)
	if err := cert.VerifyHostname("10.20.30.30"); err != nil {
		t.Fatal(err)
	}
}

func TestInstallRepairsDocumentationPublicURLAndRotatesAdminPassword(t *testing.T) {
	root := t.TempDir()
	assets := controlTestAssets(t, "repair")
	if err := Init(InitConfig{DataDir: root, ListenHost: "localhost", ListenPort: 8443, AdminPassword: "old-password"}); err != nil {
		t.Fatal(err)
	}
	id, err := LoadIdentity(root)
	if err != nil {
		t.Fatal(err)
	}
	id.ListenHost = "203.0.113.10"
	id.PublicURL = "https://203.0.113.10:8443"
	raw, err := json.MarshalIndent(id, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "identity", "identity.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Open(filepath.Join(root, "control.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.New(db).UpdatePrimaryControllerEndpointAddress(context.Background(), "https", "203.0.113.10", 8443); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if err := Install(InitConfig{
		DataDir: root, ListenPort: 8443, PublicURL: "https://10.20.30.40:8443",
		AdminPassword: "new-secure-password", AssetDir: assets, RequireAssets: true,
	}); err != nil {
		t.Fatal(err)
	}
	id, err = LoadIdentity(root)
	if err != nil || id.PublicURL != "https://10.20.30.40:8443" {
		t.Fatalf("identity=%+v err=%v", id, err)
	}
	admin, err := LoadAdminHash(root)
	if err != nil || !admin.Verify("new-secure-password") || admin.Verify("old-password") {
		t.Fatalf("admin password was not rotated: err=%v", err)
	}
}

func TestInstallRepairsRealPublicURLBeforeFirstNodeEnrollment(t *testing.T) {
	root := t.TempDir()
	assets := controlTestAssets(t, "repair-port")
	if err := Init(InitConfig{
		DataDir: root, ListenPort: 8443, PublicURL: "https://control.mesh.internal:443",
		AdminPassword: "secure-password", AssetDir: assets,
	}); err != nil {
		t.Fatal(err)
	}
	if err := Install(InitConfig{
		DataDir: root, ListenPort: 8443, PublicURL: "https://control.mesh.internal:8443",
		AssetDir: assets, RequireAssets: true,
	}); err != nil {
		t.Fatal(err)
	}
	id, err := LoadIdentity(root)
	if err != nil || id.PublicURL != "https://control.mesh.internal:8443" {
		t.Fatalf("identity=%+v err=%v", id, err)
	}
	db, err := sqlite.Open(filepath.Join(root, "control.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	eps, err := repository.New(db).ListControllerEndpoints(context.Background())
	if err != nil || len(eps) != 1 || eps[0].BaseURL() != "https://control.mesh.internal:8443" {
		t.Fatalf("endpoints=%+v err=%v", eps, err)
	}
}

func TestInstallRefusesDirectPublicURLReplacementWithEnrolledNode(t *testing.T) {
	root := t.TempDir()
	assets := controlTestAssets(t, "keep-active")
	if err := Init(InitConfig{
		DataDir: root, ListenPort: 8443, PublicURL: "https://control.mesh.internal:443",
		AdminPassword: "secure-password", AssetDir: assets,
	}); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Open(filepath.Join(root, "control.db"))
	if err != nil {
		t.Fatal(err)
	}
	store := repository.New(db)
	if err := store.InsertNode(context.Background(), nil, domain.Node{
		ID: "node-1", Name: "node-1", TransportIP: "100.127.0.1/32",
		WGPublicKey: "test-public-key", WGListenPort: 51820,
		State: domain.NodeOnlineUnlinked, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	err = Install(InitConfig{
		DataDir: root, ListenPort: 8443, PublicURL: "https://control.mesh.internal:8443",
		AssetDir: assets, RequireAssets: true,
	})
	if err == nil || !strings.Contains(err.Error(), "while 1 node(s) are enrolled") {
		t.Fatalf("err=%v", err)
	}
}

func TestInitRejectsDocumentationPublicURL(t *testing.T) {
	err := Init(InitConfig{
		DataDir: t.TempDir(), ListenPort: 8443, PublicURL: "https://203.0.113.10:8443",
		AdminPassword: "secure-password",
	})
	if err == nil || !strings.Contains(err.Error(), "real Agent-reachable") {
		t.Fatalf("err=%v", err)
	}
}

func TestControllerEndpointIPv6Formatting(t *testing.T) {
	ep := domain.ControllerEndpoint{Scheme: "https", Host: "2001:db8::1", Port: 8443}
	if got := ep.BaseURL(); got != "https://[2001:db8::1]:8443" {
		t.Fatalf("BaseURL=%q", got)
	}
}

func TestInstallRejectsUnsafeServiceUser(t *testing.T) {
	err := Install(InitConfig{DataDir: t.TempDir(), ServiceUser: "bad\nUser=root"})
	if err == nil || !strings.Contains(err.Error(), "invalid system service user") {
		t.Fatalf("err=%v", err)
	}
}

func controlTestAssets(t *testing.T, marker string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range requiredNodeAssets {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(marker+"-"+name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}
