package pki_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"strings"
	"testing"

	"github.com/FengYuchen1314/anylink/internal/security/pki"
)

func TestGenerateNetworkCAAndSignCSR(t *testing.T) {
	mat, err := pki.GenerateNetworkCA("net-1", "control.example.com")
	if err != nil {
		t.Fatal(err)
	}
	priv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	csrDER, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject: pkix.Name{CommonName: "node-a"},
	}, priv)
	if err != nil {
		t.Fatal(err)
	}
	csrPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER})
	leaf, err := pki.SignCSR(mat.CACertPEM, mat.CAKeyPEM, "net-1", "node-a", csrPEM)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(leaf), "BEGIN CERTIFICATE") {
		t.Fatal(string(leaf))
	}
	fp := pki.FingerprintSHA256(mat.CACertPEM)
	if !strings.HasPrefix(fp, "sha256:") {
		t.Fatal(fp)
	}
}

func TestControllerCertificatesUseIPSAN(t *testing.T) {
	mat, err := pki.GenerateNetworkCA("net-ip", "203.0.113.20")
	if err != nil {
		t.Fatal(err)
	}
	assertCertificateHostname(t, mat.LeafCertPEM, "203.0.113.20")
	reissued, _, err := pki.ReissueControllerCertificate(mat.CACertPEM, mat.CAKeyPEM, "net-ip", "2001:db8::20")
	if err != nil {
		t.Fatal(err)
	}
	assertCertificateHostname(t, reissued, "2001:db8::20")
}

func TestReissueControllerCertificateForMultipleHosts(t *testing.T) {
	mat, err := pki.GenerateNetworkCA("net-multi", "control.example.test")
	if err != nil {
		t.Fatal(err)
	}
	certPEM, _, err := pki.ReissueControllerCertificateForHosts(
		mat.CACertPEM, mat.CAKeyPEM, "net-multi", []string{"control.example.test", "192.0.2.10", "control.example.test"},
	)
	if err != nil {
		t.Fatal(err)
	}
	assertCertificateHostname(t, certPEM, "control.example.test")
	assertCertificateHostname(t, certPEM, "192.0.2.10")
}

func assertCertificateHostname(t *testing.T, raw []byte, host string) {
	t.Helper()
	block, _ := pem.Decode(raw)
	if block == nil {
		t.Fatal("missing certificate PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if err := cert.VerifyHostname(host); err != nil {
		t.Fatalf("hostname %s: %v", host, err)
	}
}
