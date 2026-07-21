package control_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"anylink/internal/control"
)

func testInitConfig(dir string) control.InitConfig {
	return control.InitConfig{
		DataDir:       dir,
		EndpointHost:  "ctrl.example.test",
		WGPort:        51820,
		MgmtPort:      8443,
		ListenWG:      41820, // test-only WG listen port
		ListenMgmt:    8443,
		NetworkName:   "testnet",
		AdminPassword: "correct-horse-battery",
		OverlayCIDR:   "198.18.0.0/16",
		TransportCIDR: "198.19.0.0/16",
		OverlayMTU:    1280,
		MaxNodes:      200,
		UIAllowlist:   []string{"127.0.0.1/32", "::1/128"},
	}
}

func TestInitCreatesLayoutAndRefusesReinit(t *testing.T) {
	dir := t.TempDir()
	cfg := testInitConfig(dir)
	if err := control.Init(cfg); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{
		"identity/control.json",
		"identity/ca.crt.pem",
		"identity/control.crt.pem",
		"identity/admin_password.json",
		"identity/wg_private.key",
		"identity/wg_public.key",
		"control.db",
	} {
		p := filepath.Join(dir, rel)
		if _, err := os.Stat(p); err != nil {
			t.Fatal(rel, err)
		}
	}
	// Unix: identity secrets must be 0600. Windows ACLs ignore Go's permission bits.
	if filepath.Separator == '/' {
		fi, err := os.Stat(filepath.Join(dir, "identity", "control.json"))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm()&0o077 != 0 {
			t.Fatalf("control.json mode %v", fi.Mode())
		}
	}
	if err := control.Init(cfg); !errors.Is(err, control.ErrAlreadyInitialized) {
		t.Fatalf("%v", err)
	}
	cj, err := control.LoadControlJSON(dir)
	if err != nil || cj.NetworkID == "" || cj.OverlayIP != "198.18.0.1" {
		t.Fatalf("%+v %v", cj, err)
	}
}

func TestControlRunHealthAndLogin(t *testing.T) {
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
				RootCAs:    pool,
				MinVersion: tls.VersionTLS13,
				NextProtos: []string{"http/1.1"},
				ServerName: "127.0.0.1",
			},
		},
		Timeout: 5 * time.Second,
	}

	var healthOK bool
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := client.Get("https://" + addr + "/healthz")
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == 200 && bytes.Contains(body, []byte(`"ok":true`)) {
				healthOK = true
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !healthOK {
		cancel()
		t.Fatal("healthz not ready", <-errCh)
	}

	// Dataplane: Linux enabled; other OS linux_only.
	respH, err := client.Get("https://" + addr + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	var hz map[string]any
	_ = json.NewDecoder(respH.Body).Decode(&hz)
	_ = respH.Body.Close()
	dp, _ := hz["dataplane"].(map[string]any)
	if dp == nil {
		t.Fatalf("missing dataplane: %v", hz)
	}

	body := `{"username":"admin","password":"correct-horse-battery"}`
	req, _ := http.NewRequest(http.MethodPost, "https://"+addr+"/ui/api/login", bytes.NewReader([]byte(body)))
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("login %d %s", resp.StatusCode, b)
	}
	var login map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&login)
	if login["csrf_token"] == nil {
		t.Fatal(login)
	}

	cancel()
	select {
	case <-errCh:
	case <-time.After(5 * time.Second):
		t.Fatal("run did not stop")
	}
}

func TestSystemdUnitContainsRun(t *testing.T) {
	u := control.SystemdUnit("/usr/bin/anylink", "/var/lib/anylink")
	if !bytes.Contains([]byte(u), []byte("control run --data-dir=/var/lib/anylink")) {
		t.Fatal(u)
	}
}

func TestCLIInit(t *testing.T) {
	dir := t.TempDir()
	pass := filepath.Join(dir, "pass.txt")
	_ = os.WriteFile(pass, []byte("correct-horse-battery\n"), 0o600)
	var out, errb bytes.Buffer
	code := control.RunCLI([]string{
		"init",
		"--data-dir", dir,
		"--endpoint-host", "h.example",
		"--network-name", "n",
		"--admin-password-file", pass,
		"--overlay-cidr", "198.18.0.0/16",
		"--transport-cidr", "198.19.0.0/16",
	}, &out, &errb)
	if code != 0 {
		t.Fatalf("%d %s %s", code, out.String(), errb.String())
	}
}
