package control

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"anylink/internal/controller/provisioning"
	"anylink/internal/mgmt/bootstrap"
)

// JoinService issues Join Tickets/Bundles and hosts claim authority (§9.2 / §11).
type JoinService struct {
	Root          string
	CJ            *ControlJSON
	Priv          ed25519.PrivateKey
	Pub           ed25519.PublicKey
	Ctl           *provisioning.Controller
	Bootstrap     *bootstrap.Store
	CACertPEM     []byte
	SPKIPin       string // sha256//base64 of control leaf SPKI
	MgmtBaseURL   string // optional override (tests / ListenAddr)
	placeholderBS []byte
	// DP is optional; when set, Ready installs a listener-side WG peer.
	DP *Dataplane

	extrasOnce sync.Once
	extrasMu   sync.Mutex
	extras     map[string]*claimExtras
}

func LoadJoinService(root string, cj *ControlJSON) (*JoinService, error) {
	privHex, err := os.ReadFile(filepath.Join(root, "identity", "sign_private.key"))
	if err != nil {
		return nil, err
	}
	privBytes, err := hex.DecodeString(strings.TrimSpace(string(privHex)))
	if err != nil || len(privBytes) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("control: bad sign_private.key")
	}
	priv := ed25519.PrivateKey(privBytes)
	pub := priv.Public().(ed25519.PublicKey)

	caPEM, err := os.ReadFile(filepath.Join(root, "identity", "ca.crt.pem"))
	if err != nil {
		return nil, err
	}
	leafPEM, err := os.ReadFile(filepath.Join(root, "identity", "control.crt.pem"))
	if err != nil {
		return nil, err
	}
	spki, err := spkiPinFromCertPEM(leafPEM)
	if err != nil {
		return nil, err
	}

	placeholder := []byte("anylink-bootstrap-placeholder\n")
	bs := bootstrap.NewStore()
	// Pin a placeholder bootstrap blob so anonymous GET works for tests/dev.
	_ = bs.PutAllowed(placeholder)

	return &JoinService{
		Root: root, CJ: cj, Priv: priv, Pub: pub,
		Ctl: provisioning.NewController(pub), Bootstrap: bs,
		CACertPEM: caPEM, SPKIPin: spki, placeholderBS: placeholder,
	}, nil
}

// JoinTokenResult is returned once on create (install_command must not leak later).
type JoinTokenResult struct {
	JTI            string         `json:"jti"`
	InstallCommand string         `json:"install_command"`
	Bundle         map[string]any `json:"bundle"`
	TicketJSON     string         `json:"ticket_json"`
}

// CreateToken builds a signed ticket + Join Bundle for listener_node_id (usually 1).
func (j *JoinService) CreateToken(listenerID uint64, nodeName string, claimTTLSeconds int, release string) (*JoinTokenResult, error) {
	if j == nil {
		return nil, fmt.Errorf("control: nil join service")
	}
	if listenerID == 0 {
		listenerID = 1
	}
	if claimTTLSeconds <= 0 {
		claimTTLSeconds = 900
	}
	if release == "" {
		release = "0.0.0-dev"
	}
	now := time.Now().Unix()
	jti := uuid.NewString()
	ticket := &provisioning.Ticket{
		NetworkID: j.CJ.NetworkID, JTI: jti, ListenerID: listenerID,
		ListenerEndpointHost: j.CJ.EndpointHost,
		WGEndpointPort:       j.CJ.WGPort,
		MgmtEndpointPort:     j.CJ.MgmtPort,
		IssuedAt:             now,
		ClaimBefore:          now + int64(claimTTLSeconds),
		RequestedRelease:     release,
	}
	if err := provisioning.SignTicket(j.Priv, ticket); err != nil {
		return nil, err
	}
	j.Ctl.RegisterTicket(ticket)
	ticketRaw, err := json.Marshal(ticket)
	if err != nil {
		return nil, err
	}
	ticketB64 := base64.RawURLEncoding.EncodeToString(ticketRaw)
	pubB64 := base64.RawURLEncoding.EncodeToString(j.Pub)
	pubFP := "sha256:" + sha256Hex(j.Pub)
	caB64 := base64.StdEncoding.EncodeToString(j.CACertPEM)
	caFP := "sha256:" + sha256Hex(j.CACertPEM)

	// Register current bootstrap placeholder digests for both arches.
	dig := j.Bootstrap.PutAllowed(j.placeholderBS)
	mgmtURL := j.MgmtBaseURL
	if mgmtURL == "" {
		mgmtURL = fmt.Sprintf("https://%s:%d", j.CJ.EndpointHost, j.CJ.MgmtPort)
	}

	bundle := map[string]any{
		"bundle_version":                        1,
		"network_id":                            j.CJ.NetworkID,
		"ticket":                                ticketB64,
		"controller_command_pubkey":             pubB64,
		"controller_command_pubkey_fingerprint": pubFP,
		"network_ca_cert":                       caB64,
		"network_ca_fingerprint":                caFP,
		"listener_tls_spki_pin":                 j.SPKIPin,
		"node_name":                             nodeName,
		"bootstrap_assets": map[string]any{
			"linux-amd64": map[string]string{"sha256": dig},
			"linux-arm64": map[string]string{"sha256": dig},
		},
		"mgmt_base_url": mgmtURL,
	}
	bundleJSON, err := json.Marshal(bundle)
	if err != nil {
		return nil, err
	}
	bundleB64 := base64.RawURLEncoding.EncodeToString(bundleJSON)
	cmd := fmt.Sprintf("echo %s | anylink-bootstrap install --data-dir /var/lib/anylink-bootstrap", bundleB64)
	return &JoinTokenResult{
		JTI: jti, InstallCommand: cmd, Bundle: bundle, TicketJSON: string(ticketRaw),
	}, nil
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func spkiPinFromCertPEM(pemBytes []byte) (string, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return "", fmt.Errorf("control: bad leaf pem")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return "sha256//" + base64.StdEncoding.EncodeToString(sum[:]), nil
}
