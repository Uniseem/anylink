package installer_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"anylink/internal/bootstrap/installer"
	"anylink/internal/controller/provisioning"
)

func TestInstallVerifiesAndClaims(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	ticket := &provisioning.Ticket{
		NetworkID: "11111111-1111-1111-1111-111111111111", JTI: "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa",
		ListenerID: 1, ListenerEndpointHost: "127.0.0.1",
		WGEndpointPort: 51820, MgmtEndpointPort: 8443,
		IssuedAt: now, ClaimBefore: now + 900, RequestedRelease: "0.0.0-dev",
	}
	if err := provisioning.SignTicket(priv, ticket); err != nil {
		t.Fatal(err)
	}
	ticketRaw, _ := json.Marshal(ticket)
	ctl := provisioning.NewController(pub)
	ctl.RegisterTicket(ticket)

	mux := http.NewServeMux()
	mux.HandleFunc("POST /join/claim", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			JTI, Nonce, KeyFingerprint string
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		sess, err := ctl.Claim(provisioning.ClaimRequest{
			JTI: req.JTI, Nonce: req.Nonce, KeyFingerprint: req.KeyFingerprint, Now: time.Now().Unix(),
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(sess)
	})
	mux.HandleFunc("POST /join/ready", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			JTI string `json:"jti"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		_ = ctl.MarkListenerPrepared(req.JTI)
		if err := ctl.Ready(req.JTI); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"node_id": 101, "overlay_ip": "198.18.0.101",
			"node_cert_pem": "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n",
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	caPEM := []byte("not-a-real-pem-but-hashed")
	caB64 := base64.StdEncoding.EncodeToString(caPEM)
	caSum := sha256.Sum256(caPEM)
	pubB64 := base64.RawURLEncoding.EncodeToString(pub)
	pubSum := sha256.Sum256(pub)
	bundle := map[string]any{
		"bundle_version":                        1,
		"network_id":                            ticket.NetworkID,
		"ticket":                                base64.RawURLEncoding.EncodeToString(ticketRaw),
		"controller_command_pubkey":             pubB64,
		"controller_command_pubkey_fingerprint": "sha256:" + hex.EncodeToString(pubSum[:]),
		"network_ca_cert":                       caB64,
		"network_ca_fingerprint":                "sha256:" + hex.EncodeToString(caSum[:]),
		"listener_tls_spki_pin":                 "sha256//test",
		"mgmt_base_url":                         srv.URL,
		"bootstrap_assets":                      map[string]any{},
	}
	raw, _ := json.Marshal(bundle)
	dir := t.TempDir()
	if err := installer.Install(installer.Config{
		DataDir: dir, Stdin: bytes.NewReader(raw),
		HTTPClient: srv.Client(),
	}); err != nil {
		t.Fatal(err)
	}
	stRaw, err := os.ReadFile(filepath.Join(dir, "install.json"))
	if err != nil {
		t.Fatal(err)
	}
	var st installer.InstallState
	if err := json.Unmarshal(stRaw, &st); err != nil || st.State != "ready_received" {
		t.Fatalf("%s %v", stRaw, err)
	}
}
