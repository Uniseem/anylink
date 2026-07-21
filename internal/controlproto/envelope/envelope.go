// Package envelope signs and verifies control envelopes with JCS + Ed25519 (§8.5 / §8.8 / T07).
package envelope

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"

	"anylink/internal/security/ed25519sig"
	"anylink/internal/security/jcs"
)

var (
	ErrBadSignature = errors.New("envelope: bad signature")
	ErrBadJSON      = errors.New("envelope: bad json")
)

// Down is a downlink signed command envelope (§8.5).
type Down struct {
	V            int            `json:"v"`
	NetworkID    string         `json:"network_id"`
	CommandID    string         `json:"command_id"`
	OperationID  string         `json:"operation_id"`
	Type         string         `json:"type"`
	Path         []uint64       `json:"path"`
	Epoch        uint64         `json:"epoch"`
	IssuedAt     int64          `json:"issued_at"`
	ExpiresAt    int64          `json:"expires_at"`
	Payload      map[string]any `json:"payload"`
	Signature    string         `json:"signature"`
}

// Up is a reliable uplink envelope (§8.8.1).
type Up struct {
	V          int            `json:"v"`
	NetworkID  string         `json:"network_id"`
	MsgType    string         `json:"msg_type"`
	SrcNodeID  uint64         `json:"src_node_id"`
	Path       []uint64       `json:"path"`
	Seq        uint64         `json:"seq"`
	Payload    map[string]any `json:"payload"`
	Signature  string         `json:"signature"`
}

// UpAck is a controller-signed ACK (§8.8.2).
type UpAck struct {
	V             int    `json:"v"`
	NetworkID     string `json:"network_id"`
	Type          string `json:"type"`
	TargetNodeID  uint64 `json:"target_node_id"`
	Seq           uint64 `json:"seq"`
	EnvelopeHash  string `json:"envelope_hash"`
	ResultCode    string `json:"result_code"`
	Signature     string `json:"signature"`
}

// UpNack rejects a gap (§8.8.1).
type UpNack struct {
	V            int    `json:"v"`
	NetworkID    string `json:"network_id"`
	Type         string `json:"type"`
	TargetNodeID uint64 `json:"target_node_id"`
	ExpectedSeq  uint64 `json:"expected_seq"`
	Signature    string `json:"signature"`
}

func b64urlEncode(sig []byte) string {
	return base64.RawURLEncoding.EncodeToString(sig)
}

func b64urlDecode(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(s)
}

func signMap(priv ed25519.PrivateKey, obj any) (canonical []byte, sigB64 string, err error) {
	raw, err := json.Marshal(obj)
	if err != nil {
		return nil, "", err
	}
	// Clear signature field via map rewrite.
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, "", err
	}
	delete(m, "signature")
	without, err := json.Marshal(m)
	if err != nil {
		return nil, "", err
	}
	canon, err := jcs.Canonicalize(without)
	if err != nil {
		return nil, "", err
	}
	sig, err := ed25519sig.Sign(priv, canon)
	if err != nil {
		return nil, "", err
	}
	return canon, b64urlEncode(sig), nil
}

func verifyMap(pub ed25519.PublicKey, raw []byte) error {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return ErrBadJSON
	}
	sigStr, _ := m["signature"].(string)
	sig, err := b64urlDecode(sigStr)
	if err != nil {
		return ErrBadSignature
	}
	delete(m, "signature")
	without, err := json.Marshal(m)
	if err != nil {
		return err
	}
	canon, err := jcs.Canonicalize(without)
	if err != nil {
		return err
	}
	return ed25519sig.Verify(pub, canon, sig)
}

// SignDown fills Signature and returns canonical JSON bytes (with signature).
func SignDown(priv ed25519.PrivateKey, d *Down) ([]byte, error) {
	d.V = 1
	if d.Payload == nil {
		d.Payload = map[string]any{}
	}
	_, sig, err := signMap(priv, d)
	if err != nil {
		return nil, err
	}
	d.Signature = sig
	return json.Marshal(d)
}

func VerifyDown(pub ed25519.PublicKey, raw []byte) (*Down, error) {
	if err := verifyMap(pub, raw); err != nil {
		return nil, err
	}
	var d Down
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, ErrBadJSON
	}
	return &d, nil
}

func SignUp(priv ed25519.PrivateKey, u *Up) ([]byte, error) {
	u.V = 1
	if u.Payload == nil {
		u.Payload = map[string]any{}
	}
	_, sig, err := signMap(priv, u)
	if err != nil {
		return nil, err
	}
	u.Signature = sig
	return json.Marshal(u)
}

func VerifyUp(pub ed25519.PublicKey, raw []byte) (*Up, error) {
	if err := verifyMap(pub, raw); err != nil {
		return nil, err
	}
	var u Up
	if err := json.Unmarshal(raw, &u); err != nil {
		return nil, ErrBadJSON
	}
	return &u, nil
}

func SignUpAck(priv ed25519.PrivateKey, a *UpAck) ([]byte, error) {
	a.V = 1
	a.Type = "up_ack"
	_, sig, err := signMap(priv, a)
	if err != nil {
		return nil, err
	}
	a.Signature = sig
	return json.Marshal(a)
}

func VerifyUpAck(pub ed25519.PublicKey, raw []byte) (*UpAck, error) {
	if err := verifyMap(pub, raw); err != nil {
		return nil, err
	}
	var a UpAck
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, ErrBadJSON
	}
	return &a, nil
}

func SignUpNack(priv ed25519.PrivateKey, n *UpNack) ([]byte, error) {
	n.V = 1
	n.Type = "up_nack"
	_, sig, err := signMap(priv, n)
	if err != nil {
		return nil, err
	}
	n.Signature = sig
	return json.Marshal(n)
}

func VerifyUpNack(pub ed25519.PublicKey, raw []byte) (*UpNack, error) {
	if err := verifyMap(pub, raw); err != nil {
		return nil, err
	}
	var n UpNack
	if err := json.Unmarshal(raw, &n); err != nil {
		return nil, ErrBadJSON
	}
	return &n, nil
}

// TamperBit flips one byte for tests.
func TamperBit(b []byte, i int) []byte {
	out := append([]byte(nil), b...)
	if i < 0 || i >= len(out) {
		panic(fmt.Sprintf("tamper index %d", i))
	}
	out[i] ^= 0x01
	return out
}
