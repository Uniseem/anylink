package sign_test

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/FengYuchen1314/anylink/internal/security/sign"
)

func TestLoadRejectsBadKeyLength(t *testing.T) {
	dir := t.TempDir()
	privPath := filepath.Join(dir, "bad.key")
	pubPath := filepath.Join(dir, "bad.pub")
	if err := os.WriteFile(privPath, []byte(hex.EncodeToString([]byte("too-short"))), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pubPath, []byte(hex.EncodeToString([]byte("too-short"))), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := sign.LoadPrivate(privPath); err == nil {
		t.Fatal("expected private key length error")
	}
	if _, err := sign.LoadPublic(pubPath); err == nil {
		t.Fatal("expected public key length error")
	}
}

func TestLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	kp, err := sign.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	privPath := filepath.Join(dir, "command_sign.key")
	pubPath := filepath.Join(dir, "command_sign.pub")
	if err := kp.Save(privPath, pubPath); err != nil {
		t.Fatal(err)
	}
	priv, err := sign.LoadPrivate(privPath)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := sign.LoadPublic(pubPath)
	if err != nil {
		t.Fatal(err)
	}
	msg := []byte("wiremesh-config")
	sig := sign.Sign(priv, msg)
	if !sign.Verify(pub, msg, sig) {
		t.Fatal("signature verify failed")
	}
}
