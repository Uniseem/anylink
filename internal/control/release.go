package control

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/FengYuchen1314/anylink/internal/release"
	"github.com/FengYuchen1314/anylink/internal/security/sign"
)

func writeReleaseManifest(root string, cmdKey sign.KeyPair) error {
	dir := filepath.Join(root, "assets", "releases")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	sha := map[string]string{}
	arts := map[string]string{}
	for _, arch := range []string{"linux-amd64", "linux-arm64"} {
		name := "wiremesh-agent-" + arch
		b, err := os.ReadFile(filepath.Join(root, "assets", name))
		if err != nil {
			continue
		}
		sum := sha256.Sum256(b)
		sha[arch] = hex.EncodeToString(sum[:])
		arts[arch] = name
	}
	m := release.Manifest{
		SchemaVersion: 1,
		Product:       "wiremesh",
		Slot:          "stable",
		Artifacts:     arts,
		SHA256:        sha,
	}
	if err := release.SignManifest(&m, cmdKey.Private); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "stable.json"), raw, 0o600)
}
