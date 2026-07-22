package bootstrap

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FengYuchen1314/anylink/internal/security/pki"
)

func TestValidateControllerURLRequiresHTTPS(t *testing.T) {
	for _, raw := range []string{"http://control.example:8080", "https://user@control.example", "https://control.example/path"} {
		if _, err := validateControllerURL(raw); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
	if got, err := validateControllerURL("https://control.example:8443/"); err != nil || got != "https://control.example:8443" {
		t.Fatalf("got=%q err=%v", got, err)
	}
}

func TestPinnedTLSStillVerifiesLeafSignatureAndHostname(t *testing.T) {
	mat, err := pki.GenerateNetworkCA("net-pin", "control.example.test")
	if err != nil {
		t.Fatal(err)
	}
	parse := func(raw []byte) *x509.Certificate {
		t.Helper()
		block, _ := pem.Decode(raw)
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			t.Fatal(err)
		}
		return cert
	}
	leaf := parse(mat.LeafCertPEM)
	ca := parse(mat.CACertPEM)
	sum := sha256.Sum256(ca.Raw)
	cfg := tlsConfigPin("sha256:" + hex.EncodeToString(sum[:]))
	valid := tls.ConnectionState{ServerName: "control.example.test", PeerCertificates: []*x509.Certificate{leaf, ca}}
	if err := cfg.VerifyConnection(valid); err != nil {
		t.Fatalf("valid pinned chain rejected: %v", err)
	}
	forged := *leaf
	forged.Signature = append([]byte(nil), leaf.Signature...)
	forged.Signature[0] ^= 0xff
	invalid := tls.ConnectionState{ServerName: "control.example.test", PeerCertificates: []*x509.Certificate{&forged, ca}}
	if err := cfg.VerifyConnection(invalid); err == nil {
		t.Fatal("accepted a forged leaf merely because the pinned CA was appended")
	}
	other, err := pki.GenerateNetworkCA("net-other", "control.example.test")
	if err != nil {
		t.Fatal(err)
	}
	otherCA := parse(other.CACertPEM)
	otherSum := sha256.Sum256(otherCA.Raw)
	err = tlsConfigPin("sha256:" + hex.EncodeToString(otherSum[:])).VerifyConnection(valid)
	if err == nil || !strings.Contains(err.Error(), "native HTTPS/mTLS port") {
		t.Fatalf("fingerprint mismatch guidance missing: %v", err)
	}
}

func TestInstallSystemdPointsAtDownloadedAgent(t *testing.T) {
	root := t.TempDir()
	agentPath := filepath.Join(root, "bin", "wiremesh-agent")
	if err := InstallSystemd(root, agentPath); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(root, "systemd", systemdUnitName))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{systemdArg(agentPath), "CAP_NET_ADMIN", "--data-dir"} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("unit missing %q: %s", want, raw)
		}
	}
}
