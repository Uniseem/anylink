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
