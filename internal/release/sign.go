package release

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
)

// SignManifest attaches Ed25519 signature to manifest body fields.
func SignManifest(m *Manifest, priv ed25519.PrivateKey) error {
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
	m.Signature = hex.EncodeToString(ed25519.Sign(priv, body))
	return nil
}
