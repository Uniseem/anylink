// Package release verifies signed release manifests (T15).
package release

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// Manifest is a signed controller-hosted release descriptor.
type Manifest struct {
	SchemaVersion int               `json:"schema_version"`
	Product       string            `json:"product"`
	Slot          string            `json:"slot"`
	Artifacts     map[string]string `json:"artifacts"`
	SHA256        map[string]string `json:"sha256"`
	Signature     string            `json:"signature"`
}

// Verify checks manifest signature and artifact hashes.
func Verify(m Manifest, pub ed25519.PublicKey, blobs map[string][]byte) error {
	if m.SchemaVersion != 1 {
		return fmt.Errorf("release: unsupported schema")
	}
	sig, err := hex.DecodeString(m.Signature)
	if err != nil {
		return err
	}
	body, err := json.Marshal(struct {
		SchemaVersion int               `json:"schema_version"`
		Product       string            `json:"product"`
		Slot          string            `json:"slot"`
		Artifacts     map[string]string `json:"artifacts"`
		SHA256        map[string]string `json:"sha256"`
	}{m.SchemaVersion, m.Product, m.Slot, m.Artifacts, m.SHA256})
	if err != nil {
		return err
	}
	if !ed25519.Verify(pub, body, sig) {
		return fmt.Errorf("release: invalid signature")
	}
	for name, expect := range m.SHA256 {
		b := blobs[name]
		sum := sha256.Sum256(b)
		if hex.EncodeToString(sum[:]) != expect {
			return fmt.Errorf("release: hash mismatch for %s", name)
		}
	}
	return nil
}
