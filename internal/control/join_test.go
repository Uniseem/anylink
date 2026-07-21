package control_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"anylink/internal/bootstrap/installer"
	"anylink/internal/control"

	"github.com/google/uuid"
)

func TestJoinTokenClaimBootstrapInstall(t *testing.T) {
	dir := t.TempDir()
	if err := control.Init(testInitConfig(dir)); err != nil {
		t.Fatal(err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		errCh <- control.Run(control.RunConfig{DataDir: dir, ListenAddr: addr, BaseContext: ctx})
	}()

	caPEM, err := os.ReadFile(filepath.Join(dir, "identity", "ca.crt.pem"))
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		t.Fatal("ca")
	}
	client := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				RootCAs: pool, MinVersion: tls.VersionTLS13,
				NextProtos: []string{"http/1.1"}, ServerName: "127.0.0.1",
			},
		},
		Timeout: 5 * time.Second,
	}
	waitHealthy(t, client, addr)

	// Login
	req, _ := http.NewRequest(http.MethodPost, "https://"+addr+"/ui/api/login",
		bytes.NewReader([]byte(`{"username":"admin","password":"correct-horse-battery"}`)))
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var login map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&login)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("login %d", resp.StatusCode)
	}
	csrf, _ := login["csrf_token"].(string)
	var sessionCookie string
	for _, c := range resp.Cookies() {
		if c.Name == "anylink_session" {
			sessionCookie = c.Value
		}
	}
	if csrf == "" || sessionCookie == "" {
		t.Fatalf("login missing csrf/session: %v", login)
	}

	// Create Join token
	body := `{"base_snapshot_revision":0,"listener_node_id":1,"node_name":"edge-a"}`
	req, _ = http.NewRequest(http.MethodPost, "https://"+addr+"/ui/api/tokens", bytes.NewReader([]byte(body)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", uuid.NewString())
	req.Header.Set("If-Match", `"snapshot-0"`)
	req.Header.Set("X-CSRF-Token", csrf)
	req.AddCookie(&http.Cookie{Name: "anylink_session", Value: sessionCookie})
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 202 {
		t.Fatalf("tokens %d %s", resp.StatusCode, raw)
	}
	var tokenResp map[string]any
	if err := json.Unmarshal(raw, &tokenResp); err != nil {
		t.Fatal(err)
	}
	if tokenResp["install_command"] == nil || tokenResp["jti"] == nil || tokenResp["bundle"] == nil {
		t.Fatalf("missing join fields: %v", tokenResp)
	}
	bundle, _ := tokenResp["bundle"].(map[string]any)
	digObj, _ := bundle["bootstrap_assets"].(map[string]any)
	amd, _ := digObj["linux-amd64"].(map[string]any)
	dig, _ := amd["sha256"].(string)
	if dig == "" {
		t.Fatal("missing bootstrap digest")
	}

	// Anonymous bootstrap GET
	resp, err = client.Get("https://" + addr + "/bootstrap/sha256/" + dig)
	if err != nil {
		t.Fatal(err)
	}
	blob, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("bootstrap get %d", resp.StatusCode)
	}
	sum := sha256.Sum256(blob)
	if hex.EncodeToString(sum[:]) != dig {
		t.Fatal("digest mismatch")
	}

	// Forbidden digest
	resp, err = client.Get("https://" + addr + "/bootstrap/sha256/" + "00" + dig[2:])
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("want 403 got %d", resp.StatusCode)
	}

	// Bootstrap install (claim)
	bsDir := t.TempDir()
	bundleJSON, _ := json.Marshal(bundle)
	err = installer.Install(installer.Config{
		DataDir: bsDir,
		Stdin:   bytes.NewReader(bundleJSON),
		Stdout:  io.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	stRaw, err := os.ReadFile(filepath.Join(bsDir, "install.json"))
	if err != nil {
		t.Fatal(err)
	}
	var st installer.InstallState
	if err := json.Unmarshal(stRaw, &st); err != nil {
		t.Fatal(err)
	}
	if st.State != "ready_received" || st.PendingNodeID == 0 {
		t.Fatalf("%+v", st)
	}

	// Replay claim with same nonce via HTTP
	claimBody, _ := json.Marshal(map[string]string{
		"jti": st.JTI, "nonce": st.Nonce, "key_fingerprint": st.KeyFingerprint,
	})
	req, _ = http.NewRequest(http.MethodPost, "https://"+addr+"/join/claim", bytes.NewReader(claimBody))
	req.Header.Set("Content-Type", "application/json")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("claim replay %d %s", resp.StatusCode, b)
	}

	// prepared + ready (Ready returns leaf cert payload)
	prep, _ := json.Marshal(map[string]string{"jti": st.JTI})
	req, _ = http.NewRequest(http.MethodPost, "https://"+addr+"/join/prepared", bytes.NewReader(prep))
	req.Header.Set("Content-Type", "application/json")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 204 {
		t.Fatalf("prepared %d", resp.StatusCode)
	}
	req, _ = http.NewRequest(http.MethodPost, "https://"+addr+"/join/ready", bytes.NewReader(prep))
	req.Header.Set("Content-Type", "application/json")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	readyBody, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("ready %d %s", resp.StatusCode, readyBody)
	}
	var ready map[string]any
	if err := json.Unmarshal(readyBody, &ready); err != nil {
		t.Fatal(err)
	}
	if ready["node_cert_pem"] == nil || ready["overlay_ip"] == nil || ready["node_id"] == nil {
		t.Fatalf("incomplete ready: %v", ready)
	}
	certPEM, _ := ready["node_cert_pem"].(string)
	if !strings.Contains(certPEM, "BEGIN CERTIFICATE") {
		t.Fatalf("bad cert: %q", certPEM[:min(40, len(certPEM))])
	}

	cancel()
	select {
	case <-errCh:
	case <-time.After(5 * time.Second):
		t.Fatal("run did not stop")
	}
}

func waitHealthy(t *testing.T, client *http.Client, addr string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := client.Get("https://" + addr + "/healthz")
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == 200 && bytes.Contains(body, []byte(`"ok":true`)) {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("healthz not ready")
}
