package pki_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"net/url"
	"testing"

	"github.com/FengYuchen1314/anylink/internal/security/pki"
)

func TestNodeIDFromCert(t *testing.T) {
	networkID := "net-1"
	nodeID := "node-abc"
	uri, _ := url.Parse("spiffe://wiremesh/" + networkID + "/node/" + nodeID)
	cert := &x509.Certificate{URIs: []*url.URL{uri}}
	got, err := pki.NodeIDFromCert(cert, networkID)
	if err != nil || got != nodeID {
		t.Fatalf("got=%q err=%v", got, err)
	}
}

func TestVerifyControllerURI(t *testing.T) {
	networkID := "net-1"
	uri, _ := url.Parse("spiffe://wiremesh/" + networkID + "/control")
	cert := &x509.Certificate{URIs: []*url.URL{uri}}
	if err := pki.VerifyControllerURI(cert, networkID); err != nil {
		t.Fatal(err)
	}
}

func TestSignCSRNodeIDInSPIFFE(t *testing.T) {
	mat, err := pki.GenerateNetworkCA("net-1", "localhost")
	if err != nil {
		t.Fatal(err)
	}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	csrDER, _ := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject: pkix.Name{CommonName: "node"},
	}, key)
	csrPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER})
	leaf, err := pki.SignCSR(mat.CACertPEM, mat.CAKeyPEM, "net-1", "node-xyz", csrPEM)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(leaf)
	cert, _ := x509.ParseCertificate(block.Bytes)
	got, err := pki.NodeIDFromCert(cert, "net-1")
	if err != nil || got != "node-xyz" {
		t.Fatalf("got=%q err=%v", got, err)
	}
}
