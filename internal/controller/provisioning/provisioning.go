// Package provisioning implements Join Ticket/claim/session core rules (T11 / §11).
package provisioning

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"anylink/internal/security/ed25519sig"
	"anylink/internal/security/jcs"
)

var (
	ErrTicketExpired   = errors.New("provisioning: claim_before exceeded")
	ErrTicketReplay    = errors.New("provisioning: ticket replay with different keys")
	ErrBadTicketSig    = errors.New("provisioning: bad ticket signature")
	ErrReadyBeforePrep = errors.New("provisioning: Ready before PREPARED")
	ErrAddressReuse    = errors.New("provisioning: burned address reuse")
	ErrBadSPKI         = errors.New("provisioning: SPKI pin mismatch")
	ErrBadHash         = errors.New("provisioning: asset hash mismatch")
)

// Ticket is the signed Join Ticket payload (§11.3).
type Ticket struct {
	V                    int    `json:"v"`
	NetworkID            string `json:"network_id"`
	JTI                  string `json:"jti"`
	ListenerID           uint64 `json:"listener_id"`
	ListenerEndpointHost string `json:"listener_endpoint_host"`
	WGEndpointPort       int    `json:"wg_endpoint_port"`
	MgmtEndpointPort     int    `json:"mgmt_endpoint_port"`
	IssuedAt             int64  `json:"issued_at"`
	ClaimBefore          int64  `json:"claim_before"`
	RequestedRelease     string `json:"requested_release"`
	Signature            string `json:"signature"`
}

func SignTicket(priv ed25519.PrivateKey, t *Ticket) error {
	t.V = 1
	raw, err := json.Marshal(t)
	if err != nil {
		return err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return err
	}
	delete(m, "signature")
	without, _ := json.Marshal(m)
	canon, err := jcs.Canonicalize(without)
	if err != nil {
		return err
	}
	sig, err := ed25519sig.Sign(priv, canon)
	if err != nil {
		return err
	}
	t.Signature = base64.RawURLEncoding.EncodeToString(sig)
	return nil
}

func VerifyTicket(pub ed25519.PublicKey, raw []byte) (*Ticket, error) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	sigStr, _ := m["signature"].(string)
	sig, err := base64.RawURLEncoding.DecodeString(sigStr)
	if err != nil {
		return nil, ErrBadTicketSig
	}
	delete(m, "signature")
	without, _ := json.Marshal(m)
	canon, err := jcs.Canonicalize(without)
	if err != nil {
		return nil, err
	}
	if err := ed25519sig.Verify(pub, canon, sig); err != nil {
		return nil, ErrBadTicketSig
	}
	var t Ticket
	if err := json.Unmarshal(raw, &t); err != nil {
		return nil, err
	}
	return &t, nil
}

// ClaimRequest is the first claim binding.
type ClaimRequest struct {
	JTI            string
	Nonce          string
	KeyFingerprint string
	Now            int64 // controller clock only
}

// Session tracks a Join after claim.
type Session struct {
	JTI            string `json:"jti"`
	Nonce          string `json:"nonce"`
	KeyFingerprint string `json:"key_fingerprint"`
	PendingNodeID  uint64 `json:"pending_node_id"`
	State          string `json:"state"` // claimed|listener_preparing|ready|...
	PreparedLinks  bool   `json:"prepared_links"`
}

// AddressPool tracks overlay/transport allocations and burns (§17.3).
type AddressPool struct {
	mu     sync.Mutex
	live   map[string]uint64 // ip -> node
	burned map[string]struct{}
}

func NewAddressPool() *AddressPool {
	return &AddressPool{live: map[string]uint64{}, burned: map[string]struct{}{}}
}

func (p *AddressPool) Allocate(node uint64, overlay, transport string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, ip := range []string{overlay, transport} {
		if _, ok := p.burned[ip]; ok {
			return ErrAddressReuse
		}
		if _, ok := p.live[ip]; ok {
			return fmt.Errorf("provisioning: address in use: %s", ip)
		}
	}
	p.live[overlay] = node
	p.live[transport] = node
	return nil
}

func (p *AddressPool) BurnNode(overlay, transport string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.live, overlay)
	delete(p.live, transport)
	p.burned[overlay] = struct{}{}
	p.burned[transport] = struct{}{}
}

// Controller is an in-memory Join claim authority for T11 gates.
type Controller struct {
	mu       sync.Mutex
	Pub      ed25519.PublicKey
	tickets  map[string]*Ticket // jti -> ticket
	sessions map[string]*Session
	Pool     *AddressPool
	nextNode uint64
}

func NewController(pub ed25519.PublicKey) *Controller {
	return &Controller{
		Pub: pub, tickets: map[string]*Ticket{}, sessions: map[string]*Session{},
		Pool: NewAddressPool(), nextNode: 100,
	}
}

func (c *Controller) RegisterTicket(t *Ticket) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cp := *t
	c.tickets[t.JTI] = &cp
}

// Claim applies §11.7 first-claim rules with controller clock.
func (c *Controller) Claim(req ClaimRequest) (*Session, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t, ok := c.tickets[req.JTI]
	if !ok {
		return nil, errors.New("provisioning: unknown jti")
	}
	if sess, ok := c.sessions[req.JTI]; ok {
		if sess.Nonce == req.Nonce && sess.KeyFingerprint == req.KeyFingerprint {
			cp := *sess
			return &cp, nil // idempotent retry
		}
		return nil, ErrTicketReplay
	}
	now := req.Now
	if now == 0 {
		now = time.Now().Unix()
	}
	if t.ClaimBefore > 0 && now > t.ClaimBefore {
		return nil, ErrTicketExpired
	}
	c.nextNode++
	sess := &Session{
		JTI: req.JTI, Nonce: req.Nonce, KeyFingerprint: req.KeyFingerprint,
		PendingNodeID: c.nextNode, State: "claimed",
	}
	c.sessions[req.JTI] = sess
	cp := *sess
	return &cp, nil
}

// MarkListenerPrepared records PREPARED links before Ready (§11 PREPARED-before-Ready).
func (c *Controller) MarkListenerPrepared(jti string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.sessions[jti]
	if !ok {
		return errors.New("provisioning: no session")
	}
	s.PreparedLinks = true
	s.State = "listener_preparing"
	return nil
}

// Ready transitions to ready only after listener PREPARED.
func (c *Controller) Ready(jti string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.sessions[jti]
	if !ok {
		return errors.New("provisioning: no session")
	}
	if !s.PreparedLinks {
		return ErrReadyBeforePrep
	}
	s.State = "ready"
	return nil
}

// Session returns a copy of the Join session for jti.
func (c *Controller) Session(jti string) (*Session, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.sessions[jti]
	if !ok {
		return nil, errors.New("provisioning: no session")
	}
	cp := *s
	return &cp, nil
}

// VerifyBootstrapDigest checks anonymous bootstrap asset pin.
func VerifyBootstrapDigest(wantHex string, blob []byte) error {
	sum := sha256.Sum256(blob)
	got := hex.EncodeToString(sum[:])
	if got != wantHex {
		return ErrBadHash
	}
	return nil
}

func VerifySPKIPin(want, got string) error {
	if want == "" || want != got {
		return ErrBadSPKI
	}
	return nil
}
