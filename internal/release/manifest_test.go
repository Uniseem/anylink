package release_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/FengYuchen1314/anylink/internal/release"
)

func TestSignAndVerifyManifest(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	blob := []byte("wiremesh-agent-binary")
	sum := sha256.Sum256(blob)
	m := release.Manifest{
		SchemaVersion: 1,
		Product:       "wiremesh-agent",
		Slot:          "stable",
		Artifacts:     map[string]string{"linux-amd64": "wiremesh-agent-linux-amd64"},
		SHA256:        map[string]string{"linux-amd64": hex.EncodeToString(sum[:])},
	}
	if err := release.SignManifest(&m, priv); err != nil {
		t.Fatal(err)
	}
	if err := release.Verify(m, pub, map[string][]byte{"linux-amd64": blob}); err != nil {
		t.Fatal(err)
	}
}
