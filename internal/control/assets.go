package control

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

var requiredNodeAssets = []string{
	"wiremesh-bootstrap-linux-amd64",
	"wiremesh-bootstrap-linux-arm64",
	"wiremesh-agent-linux-amd64",
	"wiremesh-agent-linux-arm64",
}

// installReleaseAssets copies a complete, architecture-labelled node release
// into the controller data directory. Partial asset sets are rejected because
// they would produce join commands that can never finish.
func installReleaseAssets(assetDir, dataDir string, required bool) error {
	if assetDir == "" {
		if required {
			return fmt.Errorf("control: --asset-dir with bootstrap and agent release binaries is required")
		}
		return nil
	}
	for _, name := range requiredNodeAssets {
		src := filepath.Join(assetDir, name)
		info, err := os.Stat(src)
		if err != nil {
			return fmt.Errorf("control: release asset %s: %w", name, err)
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return fmt.Errorf("control: release asset %s is empty or not a regular file", name)
		}
	}
	for _, name := range requiredNodeAssets {
		if err := copyFileAtomic(filepath.Join(assetDir, name), filepath.Join(dataDir, "assets", name), 0o700); err != nil {
			return fmt.Errorf("control: install release asset %s: %w", name, err)
		}
	}
	return nil
}

func copyFileAtomic(src, dest string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".asset-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		_ = tmp.Close()
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := io.Copy(tmp, in); err != nil {
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, dest); err != nil {
		return err
	}
	ok = true
	return nil
}
