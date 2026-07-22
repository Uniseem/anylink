package controlserver_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/FengYuchen1314/anylink/internal/bootstrap"
	"github.com/FengYuchen1314/anylink/internal/control"
	"github.com/FengYuchen1314/anylink/internal/controlserver"
	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/storage/repository"
	"github.com/FengYuchen1314/anylink/internal/storage/sqlite"
)

func TestNetworkLifecycleSimulateActivate(t *testing.T) {
	os.Setenv("WIREMESH_SKIP_SYSTEMD", "1")
	t.Cleanup(func() { os.Unsetenv("WIREMESH_SKIP_SYSTEMD") })

	root := t.TempDir()
	pass := "test-admin-pass"
	if err := control.Init(control.InitConfig{
		DataDir: root, ListenHost: "127.0.0.1", ListenPort: 8443, AdminPassword: pass, AssetDir: testNodeAssets(t),
	}); err != nil {
		t.Fatal(err)
	}
	_, st, baseURL, client := startTestServer(t, root, pass)

	nodeA := registerTestNode(t, client, baseURL, pass, root, "node-a")
	nodeB := registerTestNode(t, client, baseURL, pass, root, "node-b")

	linkBody, _ := json.Marshal(map[string]any{
		"name": "a-b", "initiator_node_id": nodeA, "listener_node_id": nodeB,
		"endpoint_host": "203.0.113.10", "endpoint_port": 51820,
	})
	linkResp := adminPOST(t, client, baseURL+"/api/v1/physical-links", pass, linkBody)
	linkID, _ := linkResp["ID"].(string)
	if linkID == "" {
		if s, ok := linkResp["id"].(string); ok {
			linkID = s
		}
	}
	if linkID == "" {
		t.Fatalf("link=%v", linkResp)
	}
	if err := st.UpdatePhysicalLinkState(context.Background(), nil, domain.PhysicalLinkID(linkID), domain.LinkReadyUnused); err != nil {
		t.Fatal(err)
	}

	netBody, _ := json.Marshal(map[string]any{
		"name": "test-net", "cidr": "10.88.0.0/24", "display_color": "#3366cc",
		"member_node_ids":   []string{nodeA, nodeB},
		"physical_link_ids": []string{linkID},
	})
	netResp := adminPOST(t, client, baseURL+"/api/v1/logical-networks", pass, netBody)
	netID, _ := netResp["ID"].(string)
	if netID == "" {
		if s, ok := netResp["id"].(string); ok {
			netID = s
		}
	}
	if netID == "" {
		t.Fatalf("net=%v", netResp)
	}

	sim := adminPOST(t, client, baseURL+"/api/v1/logical-networks/"+netID+"/simulate", pass, nil)
	if sim["delivered"] != true {
		t.Fatalf("simulate not delivered: %v", sim)
	}
	act := adminPOST(t, client, baseURL+"/api/v1/logical-networks/"+netID+"/activate", pass, nil)
	opID, _ := act["operation_id"].(string)
	if opID == "" {
		t.Fatalf("activate=%v", act)
	}
	if st, _ := act["state"].(string); st != "" && st != string(domain.NetworkActivating) {
		t.Fatalf("activate should stay activating until commit, got %v", act)
	}
}

func TestValidateTreeRejectsCycle(t *testing.T) {
	root := t.TempDir()
	pass := "x"
	if err := control.Init(control.InitConfig{
		DataDir: root, ListenHost: "127.0.0.1", ListenPort: 8443, AdminPassword: pass, AssetDir: testNodeAssets(t),
	}); err != nil {
		t.Fatal(err)
	}
	_, _, baseURL, client := startTestServer(t, root, pass)

	body, _ := json.Marshal(map[string]any{
		"member_node_ids":   []string{"a", "b", "c"},
		"physical_link_ids": []string{"l1", "l2", "l3"},
	})
	req, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/logical-networks/validate-tree", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+pass)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusOK {
		t.Fatal("expected cycle rejection")
	}
}

func TestCreateControllerEndpointReloadsAndPersistsCertificate(t *testing.T) {
	root := t.TempDir()
	pass := "test-admin-pass"
	if err := control.Init(control.InitConfig{
		DataDir: root, ListenHost: "127.0.0.1", ListenPort: 8443, AdminPassword: pass, AssetDir: testNodeAssets(t),
	}); err != nil {
		t.Fatal(err)
	}
	srv, _, baseURL, client := startTestServer(t, root, pass)
	body, _ := json.Marshal(map[string]any{
		"scheme": "https", "host": "new-control.example.test", "port": 443, "priority": 10,
	})
	adminPOST(t, client, baseURL+"/api/v1/controller-endpoints", pass, body)

	assertHost := func(label string, pair tls.Certificate) {
		t.Helper()
		cert, err := x509.ParseCertificate(pair.Certificate[0])
		if err != nil {
			t.Fatal(err)
		}
		if err := cert.VerifyHostname("new-control.example.test"); err != nil {
			t.Fatalf("%s certificate was not expanded: %v", label, err)
		}
	}
	live, err := srv.ServerTLSConfig().GetCertificate(&tls.ClientHelloInfo{})
	if err != nil {
		t.Fatal(err)
	}
	assertHost("live", *live)
	persisted, err := controlserver.LoadTLSCert(root)
	if err != nil {
		t.Fatal(err)
	}
	assertHost("persisted", persisted)
}

func TestControllerEndpointValidatePromoteAndPrimaryRetireGuard(t *testing.T) {
	root := t.TempDir()
	pass := "test-admin-pass"
	if err := control.Init(control.InitConfig{
		DataDir: root, ListenHost: "127.0.0.1", ListenPort: 8443, AdminPassword: pass, AssetDir: testNodeAssets(t),
	}); err != nil {
		t.Fatal(err)
	}
	_, st, baseURL, client := startTestServer(t, root, pass)
	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{
		"scheme": "https", "host": "127.0.0.1", "port": port, "priority": 1,
	})
	created := adminPOST(t, client, baseURL+"/api/v1/controller-endpoints", pass, body)
	endpointID, _ := created["id"].(string)
	if endpointID == "" {
		t.Fatalf("endpoint=%v", created)
	}
	adminPOST(t, client, baseURL+"/api/v1/controller-endpoints/"+endpointID+"/validate", pass, nil)
	adminPOST(t, client, baseURL+"/api/v1/controller-endpoints/"+endpointID+"/promote", pass, nil)
	endpoint, err := st.GetControllerEndpoint(context.Background(), domain.ControllerEndpointID(endpointID))
	if err != nil || endpoint.State != domain.EndpointActivePrimary {
		t.Fatalf("endpoint=%+v err=%v", endpoint, err)
	}
	identity, err := control.LoadIdentity(root)
	if err != nil || identity.PublicURL != baseURL {
		t.Fatalf("identity=%+v err=%v want=%s", identity, err, baseURL)
	}
	req, _ := http.NewRequest(http.MethodPost, baseURL+"/api/v1/controller-endpoints/"+endpointID+"/retire", nil)
	req.Header.Set("Authorization", "Bearer "+pass)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("primary retire status=%d", resp.StatusCode)
	}
}

func TestControlInstallWritesUnit(t *testing.T) {
	root := t.TempDir()
	if err := control.Install(control.InitConfig{
		DataDir: root, ListenHost: "127.0.0.1", ListenPort: 8443, AdminPassword: "secret",
	}); err != nil {
		t.Fatal(err)
	}
	unitPath := filepath.Join(root, "systemd", "wiremesh-control.service")
	b, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b, []byte("ExecStart=")) {
		t.Fatalf("bad unit: %s", b)
	}
}

func startTestServer(t *testing.T, root, pass string) (*controlserver.Server, *repository.Store, string, *http.Client) {
	t.Helper()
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
	t.Cleanup(func() { _ = db.Close() })
	st := repository.New(db)
	cmdPub, _ := os.ReadFile(filepath.Join(root, "identity", "command_sign.pub"))
	srv := controlserver.New(controlserver.Config{
		DataDir: root,
		Identity: controlserver.Identity{
			NetworkID: id.NetworkID, ListenHost: id.ListenHost, ListenPort: id.ListenPort,
		},
		Admin: admin, Store: st,
		CACertPEM: caPEM, CAKeyPEM: caKeyPEM, LeafCert: leaf, CmdPub: cmdPub,
	})
	ln, err := tls.Listen("tcp", "127.0.0.1:0", srv.ServerTLSConfig())
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	baseURL := fmt.Sprintf("https://127.0.0.1:%d", port)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = srv.ServeListener(ctx, ln) }()
	client := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true}, //nolint:gosec
		},
	}
	return srv, st, baseURL, client
}

func adminPOST(t *testing.T, client *http.Client, url, pass string, body []byte) map[string]any {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+pass)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		t.Fatalf("POST %s status=%d body=%s", url, resp.StatusCode, b)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func registerTestNode(t *testing.T, client *http.Client, baseURL, pass, root, name string) string {
	t.Helper()
	tokResp := adminPOST(t, client, baseURL+"/api/v1/join-tokens", pass, nil)
	bundleRaw, _ := json.Marshal(tokResp["bundle"])
	var m map[string]any
	_ = json.Unmarshal(bundleRaw, &m)
	m["controller_endpoints"] = []string{baseURL}
	bundleJSON, _ := json.Marshal(m)
	nodeRoot := filepath.Join(root, name)
	res, err := bootstrap.NodeInstall(bootstrap.InstallConfig{
		DataDir: nodeRoot, Bundle: bundleJSON, NodeName: name,
	})
	if err != nil {
		t.Fatal(err)
	}
	return res.NodeID
}
