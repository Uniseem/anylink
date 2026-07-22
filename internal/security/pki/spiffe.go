package pki

import (
	"crypto/x509"
	"fmt"
	"net/url"
	"strings"
)

// NodeIDFromCert extracts node id from agent leaf SPIFFE URI.
func NodeIDFromCert(cert *x509.Certificate, networkID string) (string, error) {
	if cert == nil {
		return "", fmt.Errorf("pki: no client cert")
	}
	wantPrefix := fmt.Sprintf("spiffe://wiremesh/%s/node/", networkID)
	for _, u := range cert.URIs {
		if u == nil {
			continue
		}
		s := u.String()
		if strings.HasPrefix(s, wantPrefix) {
			id := strings.TrimPrefix(s, wantPrefix)
			if id == "" {
				return "", fmt.Errorf("pki: empty node id in cert")
			}
			return id, nil
		}
	}
	return "", fmt.Errorf("pki: cert missing node spiffe uri")
}

// VerifyControllerURI checks control-plane SPIFFE URI on server cert.
func VerifyControllerURI(cert *x509.Certificate, networkID string) error {
	if cert == nil {
		return fmt.Errorf("pki: no server cert")
	}
	want := (&url.URL{Scheme: "spiffe", Host: "wiremesh", Path: networkID + "/control"}).String()
	for _, u := range cert.URIs {
		if u != nil && u.String() == want {
			return nil
		}
	}
	return fmt.Errorf("pki: controller uri mismatch")
}
