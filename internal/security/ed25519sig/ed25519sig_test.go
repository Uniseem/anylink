package ed25519sig_test

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"anylink/internal/security/ed25519sig"
	"anylink/internal/security/jcs"
)

type sigGolden struct {
	Name              string          `json:"name"`
	SeedB64URL        string          `json:"seed_b64url"`
	PublicKeyB64URL   string          `json:"public_key_b64url"`
	Input             json.RawMessage `json:"input"`
	Canonical         string          `json:"canonical"`
	SignatureB64URL   string          `json:"signature_b64url"`
}

func TestGoldenSignatures(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "testdata", "golden", "signatures")
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range ents {
		if ent.IsDir() || filepath.Ext(ent.Name()) != ".json" {
			continue
		}
		path := filepath.Join(dir, ent.Name())
		t.Run(ent.Name(), func(t *testing.T) {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var g sigGolden
			if err := json.Unmarshal(raw, &g); err != nil {
				t.Fatal(err)
			}
			canon, err := jcs.Canonicalize(g.Input)
			if err != nil {
				t.Fatal(err)
			}
			if string(canon) != g.Canonical {
				t.Fatalf("canonical mismatch\n got: %s\nwant: %s", canon, g.Canonical)
			}
			seed, err := base64.RawURLEncoding.DecodeString(g.SeedB64URL)
			if err != nil {
				t.Fatal(err)
			}
			priv := ed25519.NewKeyFromSeed(seed)
			pub := priv.Public().(ed25519.PublicKey)
			wantPub, err := base64.RawURLEncoding.DecodeString(g.PublicKeyB64URL)
			if err != nil {
				t.Fatal(err)
			}
			if !bytesEqual(pub, wantPub) {
				t.Fatalf("public key mismatch")
			}
			sig, err := ed25519sig.Sign(priv, canon)
			if err != nil {
				t.Fatal(err)
			}
			wantSig, err := base64.RawURLEncoding.DecodeString(g.SignatureB64URL)
			if err != nil {
				t.Fatal(err)
			}
			if !bytesEqual(sig, wantSig) {
				t.Fatalf("signature mismatch\n got: %s\nwant: %s",
					base64.RawURLEncoding.EncodeToString(sig), g.SignatureB64URL)
			}
			if err := ed25519sig.Verify(pub, canon, sig); err != nil {
				t.Fatal(err)
			}
			// Tamper must fail.
			bad := append([]byte(nil), canon...)
			bad[len(bad)-2] ^= 0x01
			if err := ed25519sig.Verify(pub, bad, sig); err == nil {
				t.Fatal("expected verify failure on tampered message")
			}
		})
	}
}

func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
