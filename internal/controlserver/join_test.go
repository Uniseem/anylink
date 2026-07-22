package controlserver_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/FengYuchen1314/anylink/internal/bootstrap"
	"github.com/FengYuchen1314/anylink/internal/control"
	"github.com/FengYuchen1314/anylink/internal/controlserver"
	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/storage/repository"
	"github.com/FengYuchen1314/anylink/internal/storage/sqlite"
)

func TestJoinFlowInitTokenRegister(t *testing.T) {
	os.Setenv("WIREMESH_SKIP_SYSTEMD", "1")
	t.Cleanup(func() { os.Unsetenv("WIREMESH_SKIP_SYSTEMD") })

	root := t.TempDir()
	assets := testNodeAssets(t)
	pass := "test-admin-pass"
	if err := control.Init(control.InitConfig{
		DataDir: root, ListenHost: "127.0.0.1", ListenPort: 8443, AdminPassword: pass, AssetDir: assets,
	}); err != nil {
		t.Fatal(err)
	}
	id, err := control.LoadIdentity(root)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := control.LoadAdminHash(root)
	if err != nil {
		t.Fatal(err)
	}
	caPEM, _ := os.ReadFile(filepath.Join(root, "identity", "ca.crt.pem"))
	caKeyPEM, _ := os.ReadFile(filepath.Join(root, "identity", "ca.key.pem"))
	leaf, err := controlserver.LoadTLSCert(root)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Open(filepath.Join(root, "control.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	st := repository.New(db)

	srv := controlserver.New(controlserver.Config{
		DataDir: root,
		Identity: controlserver.Identity{
			NetworkID: id.NetworkID, ListenHost: id.ListenHost, ListenPort: id.ListenPort,
		},
		Admin: admin, Store: st,
		CACertPEM: caPEM, CAKeyPEM: caKeyPEM, LeafCert: leaf,
	})
	ln, err := tls.Listen("tcp", "127.0.0.1:0", srv.ServerTLSConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	port := ln.Addr().(*net.TCPAddr).Port
	baseURL := fmt.Sprintf("https://127.0.0.1:%d", port)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_ = srv.ServeListener(ctx, ln)
	}()

	client := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true}, //nolint:gosec
		},
	}
	req, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/join-tokens", nil)
	req.Header.Set("Authorization", "Bearer "+pass)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("join-tokens status=%d body=%s", resp.StatusCode, body)
	}
	var tok struct {
		Bundle json.RawMessage `json:"bundle"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tok); err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(tok.Bundle, &m); err != nil {
		t.Fatal(err)
	}
	m["controller_endpoints"] = []string{baseURL}
	bundleJSON, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}

	nodeRoot := filepath.Join(root, "node")
	res, err := bootstrap.NodeInstall(bootstrap.InstallConfig{
		DataDir: nodeRoot, Bundle: bundleJSON, NodeName: "test-node",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.State != string(domain.NodeOnlineUnlinked) {
		t.Fatalf("state=%q", res.State)
	}
	n, err := st.GetNode(context.Background(), domain.NodeID(res.NodeID))
	if err != nil {
		t.Fatal(err)
	}
	if n.State != domain.NodeOnlineUnlinked || n.TransportIP == "" {
		t.Fatalf("node=%+v", n)
	}
	if _, err := os.Stat(filepath.Join(nodeRoot, "identity", "node.crt.pem")); err != nil {
		t.Fatal(err)
	}
}

func testNodeAssets(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{
		"wiremesh-bootstrap-linux-amd64", "wiremesh-bootstrap-linux-arm64",
		"wiremesh-agent-linux-amd64", "wiremesh-agent-linux-arm64",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("test-release-"+name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestControlInitIdempotent(t *testing.T) {
	root := t.TempDir()
	cfg := control.InitConfig{DataDir: root, ListenHost: "127.0.0.1", ListenPort: 9443, AdminPassword: "x"}
	if err := control.Init(cfg); err != nil {
		t.Fatal(err)
	}
	if err := control.Init(cfg); err != control.ErrAlreadyInitialized {
		t.Fatalf("got %v", err)
	}
}

func TestJoinTokenUnauthorized(t *testing.T) {
	root := t.TempDir()
	if err := control.Init(control.InitConfig{
		DataDir: root, ListenHost: "127.0.0.1", ListenPort: 8443, AdminPassword: "secret",
	}); err != nil {
		t.Fatal(err)
	}
	id, _ := control.LoadIdentity(root)
	admin, _ := control.LoadAdminHash(root)
	caPEM, _ := os.ReadFile(filepath.Join(root, "identity", "ca.crt.pem"))
	caKeyPEM, _ := os.ReadFile(filepath.Join(root, "identity", "ca.key.pem"))
	leaf, _ := controlserver.LoadTLSCert(root)
	db, _ := sqlite.Open(filepath.Join(root, "control.db"))
	defer func() { _ = db.Close() }()
	st := repository.New(db)
	srv := controlserver.New(controlserver.Config{
		DataDir: root,
		Identity: controlserver.Identity{
			NetworkID: id.NetworkID, ListenHost: id.ListenHost, ListenPort: id.ListenPort,
		},
		Admin: admin, Store: st,
		CACertPEM: caPEM, CAKeyPEM: caKeyPEM, LeafCert: leaf,
	})
	ln, _ := tls.Listen("tcp", "127.0.0.1:0", srv.ServerTLSConfig())
	defer func() { _ = ln.Close() }()
	port := ln.Addr().(*net.TCPAddr).Port
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.ServeListener(ctx, ln) }()
	client := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true}, //nolint:gosec
		},
	}
	resp, err := client.Post(fmt.Sprintf("https://127.0.0.1:%d/api/v1/join-tokens", port), "application/json", bytes.NewReader(nil))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status=%d", resp.StatusCode)
	}
}
