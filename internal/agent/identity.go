// Package agent runs the WireMesh node agent (T04 / §16).
package agent

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/FengYuchen1314/anylink/internal/security/pki"
)

const DefaultDataDir = "/var/lib/wiremesh"

// Identity is persisted node metadata (§16.1).
type Identity struct {
	NodeID              string   `json:"node_id"`
	NetworkID           string   `json:"network_id"`
	TransportIP         string   `json:"transport_ip"`
	ControllerEndpoints []string `json:"controller_endpoints"`
}

// Material is TLS client credentials loaded from disk.
type Material struct {
	Identity Identity
	CACert   []byte
	CertPEM  []byte
	KeyPEM   []byte
}

// LoadMaterial reads identity and mTLS credentials from dataDir.
func LoadMaterial(dataDir string) (*Material, error) {
	root := dataDir
	if root == "" {
		root = DefaultDataDir
	}
	id, err := loadIdentity(root)
	if err != nil {
		return nil, err
	}
	ca, err := readFirst(root, filepath.Join("keys", "network.ca.pem"), filepath.Join("identity", "network.ca.pem"))
	if err != nil {
		return nil, err
	}
	cert, err := readFirst(root, filepath.Join("keys", "agent.crt"), filepath.Join("identity", "node.crt.pem"))
	if err != nil {
		return nil, err
	}
	key, err := readFirst(root, filepath.Join("keys", "agent.key"), filepath.Join("identity", "agent.key.pem"))
	if err != nil {
		return nil, err
	}
	return &Material{Identity: id, CACert: ca, CertPEM: cert, KeyPEM: key}, nil
}

func loadIdentity(root string) (Identity, error) {
	for _, name := range []string{"identity.json", filepath.Join("identity", "node.json")} {
		b, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			continue
		}
		var id Identity
		if err := decodeJSON(b, &id); err != nil {
			return Identity{}, err
		}
		if id.NodeID != "" && id.NetworkID != "" {
			return id, nil
		}
	}
	return Identity{}, fmt.Errorf("agent: identity not found under %s", root)
}

func readFirst(root string, names ...string) ([]byte, error) {
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join(root, n))
		if err == nil {
			return b, nil
		}
	}
	return nil, fmt.Errorf("agent: missing %v under %s", names, root)
}

// SaveControllerEndpoints rewrites controller endpoint list in identity.json.
func SaveControllerEndpoints(dataDir string, urls []string) error {
	root := dataDir
	if root == "" {
		root = DefaultDataDir
	}
	urls, err := normalizeControllerEndpoints(urls)
	if err != nil {
		return err
	}
	id, err := loadIdentity(root)
	if err != nil {
		return err
	}
	id.ControllerEndpoints = urls
	for _, name := range []string{"identity.json", filepath.Join("identity", "node.json")} {
		path := filepath.Join(root, name)
		if _, err := os.Stat(path); err != nil {
			continue
		}
		b, err := json.MarshalIndent(id, "", "  ")
		if err != nil {
			return err
		}
		return writeAtomic(path, b, 0o600)
	}
	return fmt.Errorf("agent: identity not found under %s", root)
}

// TLSCertificate builds a client certificate for controller mTLS.
func (m *Material) TLSCertificate() (tls.Certificate, error) {
	return tls.X509KeyPair(m.CertPEM, m.KeyPEM)
}

// ClientTLSConfig returns mTLS config verifying controller against network CA.
func (m *Material) ClientTLSConfig() (*tls.Config, error) {
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(m.CACert) {
		return nil, fmt.Errorf("agent: bad network ca")
	}
	cert, err := m.TLSCertificate()
	if err != nil {
		return nil, err
	}
	networkID := m.Identity.NetworkID
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		RootCAs:      pool,
		Certificates: []tls.Certificate{cert},
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return fmt.Errorf("agent: controller cert missing")
			}
			return pki.VerifyControllerURI(cs.PeerCertificates[0], networkID)
		},
	}, nil
}
