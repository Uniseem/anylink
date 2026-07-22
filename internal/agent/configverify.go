package agent

import (
	"crypto/ed25519"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/FengYuchen1314/anylink/internal/compiler"
	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/security/sign"
)

// VerifyDesiredConfig checks hash and optional Ed25519 signature (§15.1 / §22).
func VerifyDesiredConfig(raw []byte, wantHash, sigHex string, cmdPub ed25519.PublicKey) error {
	cfg, err := domain.ParseDesiredConfig(raw)
	if err != nil {
		return err
	}
	got, err := compiler.HashDesired(cfg)
	if err != nil {
		return err
	}
	if wantHash != "" && got != wantHash {
		return fmt.Errorf("agent: config hash mismatch")
	}
	if len(cmdPub) != ed25519.PublicKeySize {
		return fmt.Errorf("agent: controller command public key unavailable")
	}
	if sigHex == "" {
		return fmt.Errorf("agent: config signature required")
	}
	sig, err := hex.DecodeString(sigHex)
	if err != nil {
		return err
	}
	if !sign.Verify(cmdPub, raw, sig) {
		return fmt.Errorf("agent: invalid config signature")
	}
	return nil
}

func loadCommandPubkey(root string) (ed25519.PublicKey, error) {
	b, err := readFirst(root, "keys/command.pub", "identity/command.pub")
	if err != nil {
		return nil, err
	}
	s := strings.TrimSpace(string(b))
	if dec, err := hex.DecodeString(s); err == nil && len(dec) == ed25519.PublicKeySize {
		return ed25519.PublicKey(dec), nil
	}
	return sign.PublicFromBase64URL(s)
}
