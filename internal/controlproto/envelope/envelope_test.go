package envelope_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"

	"anylink/internal/controlproto/envelope"
)

func TestSignVerifyDownAndTamper(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	d := &envelope.Down{
		NetworkID: "11111111-1111-1111-1111-111111111111",
		CommandID: "22222222-2222-2222-2222-222222222222",
		Type:      "CONFIG_PREPARE",
		Path:      []uint64{1, 3, 7},
		Epoch:     12,
		Payload:   map[string]any{"x": float64(1)},
	}
	raw, err := envelope.SignDown(priv, d)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := envelope.VerifyDown(priv.Public().(ed25519.PublicKey), raw); err != nil {
		t.Fatal(err)
	}
	bad := envelope.TamperBit(raw, len(raw)/2)
	if _, err := envelope.VerifyDown(priv.Public().(ed25519.PublicKey), bad); err == nil {
		t.Fatal("tampered bytes must fail")
	}
}

func TestUpAckNack(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub := priv.Public().(ed25519.PublicKey)
	ackRaw, err := envelope.SignUpAck(priv, &envelope.UpAck{
		NetworkID:    "11111111-1111-1111-1111-111111111111",
		TargetNodeID: 7, Seq: 3, EnvelopeHash: "sha256:ab", ResultCode: "accepted",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := envelope.VerifyUpAck(pub, ackRaw); err != nil {
		t.Fatal(err)
	}
	nackRaw, err := envelope.SignUpNack(priv, &envelope.UpNack{
		NetworkID:    "11111111-1111-1111-1111-111111111111",
		TargetNodeID: 7, ExpectedSeq: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := envelope.VerifyUpNack(pub, nackRaw); err != nil {
		t.Fatal(err)
	}
}
