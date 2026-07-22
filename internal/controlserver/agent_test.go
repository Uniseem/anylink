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
	"time"

	"github.com/FengYuchen1314/anylink/internal/agent"
	"github.com/FengYuchen1314/anylink/internal/bootstrap"
	"github.com/FengYuchen1314/anylink/internal/control"
	"github.com/FengYuchen1314/anylink/internal/controlserver"
	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/netlinkmgr"
	"github.com/FengYuchen1314/anylink/internal/storage/repository"
	"github.com/FengYuchen1314/anylink/internal/storage/sqlite"
	"github.com/FengYuchen1314/anylink/internal/wgmanager"
)

func TestAgentHeartbeatMTLS(t *testing.T) {
	os.Setenv("WIREMESH_SKIP_SYSTEMD", "1")
	t.Cleanup(func() { os.Unsetenv("WIREMESH_SKIP_SYSTEMD") })

	root := t.TempDir()
	pass := "admin"
	if err := control.Init(control.InitConfig{
		DataDir: root, ListenHost: "127.0.0.1", ListenPort: 8443, AdminPassword: pass, AssetDir: testNodeAssets(t),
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
		Admin: admin, Store: st, CACertPEM: caPEM, CAKeyPEM: caKeyPEM, LeafCert: leaf,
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
	go func() { _ = srv.ServeListener(ctx, ln) }()

	adminClient := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true}, //nolint:gosec
		},
	}
	req, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/join-tokens", nil)
	req.Header.Set("Authorization", "Bearer "+pass)
	resp, err := adminClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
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
		DataDir: nodeRoot, Bundle: bundleJSON, NodeName: "hb-node",
	})
	if err != nil {
		t.Fatal(err)
	}

	agentCtx, agentStop := context.WithCancel(context.Background())
	defer agentStop()
	mem := wgmanager.NewMemoryBackend()
	nlMem := netlinkmgr.NewMemoryBackend()
	go func() {
		_ = agent.Run(agent.RunConfig{
			DataDir: nodeRoot, HeartbeatInterval: 100 * time.Millisecond, BaseContext: agentCtx,
			WGApplier: &agent.ConfigApplier{
				WireGuard: &wgmanager.Manager{Backend: mem},
				Netlink:   &netlinkmgr.Manager{Backend: nlMem},
			},
		})
	}()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		n, err := st.GetNode(context.Background(), domain.NodeID(res.NodeID))
		if err == nil && n.State == domain.NodeOnlineUnlinked {
			if _, err := os.Stat(filepath.Join(nodeRoot, "systemd", "wiremesh-agent.service")); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(nodeRoot, "identity.json")); err != nil {
				t.Fatal(err)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("heartbeat did not update node")
}

func TestAgentHeartbeatUnauthorized(t *testing.T) {
	root := t.TempDir()
	if err := control.Init(control.InitConfig{
		DataDir: root, ListenHost: "127.0.0.1", ListenPort: 8443, AdminPassword: "x",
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
		Admin: admin, Store: st, CACertPEM: caPEM, CAKeyPEM: caKeyPEM, LeafCert: leaf,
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
	resp, err := client.Post(
		fmt.Sprintf("https://127.0.0.1:%d/api/v1/agent/heartbeat", port),
		"application/json",
		bytes.NewReader([]byte(`{"applied_config_version":0,"agent_version":"test","health":"ok"}`)),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status=%d body=%s", resp.StatusCode, body)
	}
}
