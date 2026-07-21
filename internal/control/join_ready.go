package control

import (
	"crypto"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

// claimExtras holds CSR/WG material bound at first claim (not in provisioning.Session).
type claimExtras struct {
	NodeName      string
	CSRPPEM       string
	WGPublicHex   string
	SignPublicHex string
	OverlayIP     string
	TransportIP   string
	NodeCertPEM   string
	CertSerial    string
	ReadyPayload  map[string]any
}

func (j *JoinService) lockExtras() {
	j.extrasOnce.Do(func() {
		j.extras = map[string]*claimExtras{}
	})
	j.extrasMu.Lock()
}

func (j *JoinService) unlockExtras() { j.extrasMu.Unlock() }

// IssueLeafFromCSR signs a node leaf under the Network CA (§9.3 / §11.9).
func (j *JoinService) IssueLeafFromCSR(nodeID uint64, csrPEM []byte) (certPEM []byte, serial string, err error) {
	block, _ := pem.Decode(csrPEM)
	if block == nil {
		return nil, "", fmt.Errorf("control: bad csr pem")
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		return nil, "", err
	}
	if err := csr.CheckSignature(); err != nil {
		return nil, "", fmt.Errorf("control: csr signature: %w", err)
	}
	caCert, caKey, err := j.loadCA()
	if err != nil {
		return nil, "", err
	}
	now := time.Now().UTC()
	if now.Year() < 2020 {
		return nil, "", ErrClockOutOfRange
	}
	leafSerial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, "", err
	}
	uri, err := url.Parse(fmt.Sprintf("spiffe://anylink/%s/node/%d", j.CJ.NetworkID, nodeID))
	if err != nil {
		return nil, "", err
	}
	// leaf_not_after = min(now+2y, ca_not_after - 180d)
	notAfter := now.Add(2 * 365 * 24 * time.Hour)
	safety := caCert.NotAfter.Add(-180 * 24 * time.Hour)
	if safety.Before(notAfter) {
		notAfter = safety
	}
	tmpl := &x509.Certificate{
		SerialNumber: leafSerial,
		Subject:      pkix.Name{CommonName: fmt.Sprintf("anylink-node-%d", nodeID)},
		NotBefore:    now.Add(-1 * time.Hour),
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		URIs:         []*url.URL{uri},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, csr.PublicKey, caKey)
	if err != nil {
		return nil, "", err
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return certPEM, leafSerial.Text(16), nil
}

func (j *JoinService) loadCA() (*x509.Certificate, crypto.Signer, error) {
	caPEM, err := os.ReadFile(filepath.Join(j.Root, "identity", "ca.crt.pem"))
	if err != nil {
		return nil, nil, err
	}
	keyPEM, err := os.ReadFile(filepath.Join(j.Root, "identity", "ca.key.pem"))
	if err != nil {
		return nil, nil, err
	}
	block, _ := pem.Decode(caPEM)
	if block == nil {
		return nil, nil, fmt.Errorf("control: bad ca cert")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, nil, err
	}
	kblock, _ := pem.Decode(keyPEM)
	if kblock == nil {
		return nil, nil, fmt.Errorf("control: bad ca key")
	}
	key, err := x509.ParseECPrivateKey(kblock.Bytes)
	if err != nil {
		return nil, nil, err
	}
	return cert, key, nil
}

func allocateHost(cidr string, nodeID uint64) (string, error) {
	p, err := netip.ParsePrefix(cidr)
	if err != nil {
		return "", err
	}
	if nodeID == 0 || nodeID > 0xffffff {
		return "", fmt.Errorf("control: bad node id for address")
	}
	base := p.Addr()
	if !base.Is4() {
		return "", fmt.Errorf("control: only IPv4 pools in v1 Ready")
	}
	b := base.As4()
	n := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	n += uint32(nodeID)
	addr := netip.AddrFrom4([4]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)})
	if !p.Contains(addr) {
		return "", fmt.Errorf("control: allocated address outside pool")
	}
	return addr.String(), nil
}

func (j *JoinService) buildReadyPayload(jti string, pendingNodeID uint64, ex *claimExtras) (map[string]any, error) {
	if ex.ReadyPayload != nil {
		return ex.ReadyPayload, nil
	}
	if ex.NodeCertPEM == "" {
		if ex.CSRPPEM == "" {
			priv, err := generateECDSA()
			if err != nil {
				return nil, err
			}
			csrDER, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
				Subject: pkix.Name{CommonName: fmt.Sprintf("anylink-node-%d", pendingNodeID)},
			}, priv)
			if err != nil {
				return nil, err
			}
			ex.CSRPPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER}))
		}
		certPEM, serial, err := j.IssueLeafFromCSR(pendingNodeID, []byte(ex.CSRPPEM))
		if err != nil {
			return nil, err
		}
		ex.NodeCertPEM = string(certPEM)
		ex.CertSerial = serial
	}
	overlay, transport := ex.OverlayIP, ex.TransportIP
	if overlay == "" || transport == "" {
		var err error
		overlay, err = allocateHost(j.CJ.OverlayCIDR, pendingNodeID)
		if err != nil {
			return nil, err
		}
		transport, err = allocateHost(j.CJ.TransportCIDR, pendingNodeID)
		if err != nil {
			return nil, err
		}
		if err := j.Ctl.Pool.Allocate(pendingNodeID, overlay, transport); err != nil {
			return nil, err
		}
		ex.OverlayIP, ex.TransportIP = overlay, transport
	}

	parentWG, _ := os.ReadFile(filepath.Join(j.Root, "identity", "wg_public.key"))
	parentWGHex := string(bytesTrim(parentWG))

	payload := map[string]any{
		"node_id":                   pendingNodeID,
		"network_id":                j.CJ.NetworkID,
		"jti":                       jti,
		"overlay_ip":                overlay,
		"transport_ip":              transport,
		"node_cert_pem":             ex.NodeCertPEM,
		"cert_serial":               ex.CertSerial,
		"network_ca_cert_pem":       string(j.CACertPEM),
		"controller_command_pubkey": base64.RawURLEncoding.EncodeToString(j.Pub),
		"parent_node_id":            uint64(1),
		"parent_wg_public_key":      parentWGHex,
		"parent_transport_ip":       j.CJ.TransportIP,
		"parent_overlay_ip":         j.CJ.OverlayIP,
		"parent_wg_endpoint":        fmt.Sprintf("%s:%d", j.CJ.EndpointHost, j.CJ.WGPort),
		"parent_mgmt_endpoint":      fmt.Sprintf("%s:%d", j.CJ.EndpointHost, j.CJ.MgmtPort),
		"overlay_mtu":               j.CJ.OverlayMTU,
		"config_version":            1,
		"provisional_node_config": map[string]any{
			"node_id": pendingNodeID, "network_id": j.CJ.NetworkID,
			"overlay_ip": overlay, "transport_ip": transport,
		},
	}
	ex.ReadyPayload = payload
	return payload, nil
}

func bytesTrim(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r' || b[len(b)-1] == ' ') {
		b = b[:len(b)-1]
	}
	return b
}

// GenerateNodeCSR is a helper producing a CSR PEM + private key PEM.
func GenerateNodeCSR(nodeName string) (csrPEM, keyPEM []byte, err error) {
	priv, err := generateECDSA()
	if err != nil {
		return nil, nil, err
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject: pkix.Name{CommonName: nodeName},
	}, priv)
	if err != nil {
		return nil, nil, err
	}
	csrPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})
	keyPEM, err = marshalPrivate(priv)
	return csrPEM, keyPEM, err
}
