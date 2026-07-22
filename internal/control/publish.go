package control

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/FengYuchen1314/anylink/internal/security/sign"
)

// PublishAssets builds linux binaries and refreshes signed release manifest under root/assets.
func PublishAssets(root string) error {
	if root == "" {
		root = DefaultDataDir
	}
	if err := os.MkdirAll(filepath.Join(root, "assets"), 0o700); err != nil {
		return err
	}
	for _, spec := range []struct {
		arch, bin string
	}{
		{"linux-amd64", "wiremesh-control"},
		{"linux-amd64", "wiremesh-agent"},
		{"linux-amd64", "wiremesh-bootstrap"},
		{"linux-arm64", "wiremesh-agent"},
		{"linux-arm64", "wiremesh-bootstrap"},
	} {
		out := filepath.Join(root, "assets", spec.bin+"-"+spec.arch)
		if spec.bin == "wiremesh-control" && spec.arch != "linux-amd64" {
			continue
		}
		goarch := "amd64"
		if spec.arch == "linux-arm64" {
			goarch = "arm64"
		}
		cmd := exec.Command("go", "build", "-o", out, "./cmd/"+spec.bin)
		cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+goarch, "CGO_ENABLED=0")
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("publish %s: %w", spec.bin, err)
		}
	}
	keyPath := filepath.Join(root, "identity", "command_sign.key")
	priv, err := sign.LoadPrivate(keyPath)
	if err != nil {
		return err
	}
	return writeReleaseManifest(root, sign.KeyPair{Private: priv})
}

// AssetSHA256 returns hex sha256 for an asset file under root/assets.
func AssetSHA256(root, name string) (string, error) {
	b, err := os.ReadFile(filepath.Join(root, "assets", name))
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}
