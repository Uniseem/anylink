package agent

import (
	"os"
	"path/filepath"
)

func loadWGPrivateKeyHex(root string) (string, error) {
	for _, name := range []string{filepath.Join("keys", "wg.key"), filepath.Join("identity", "wg.key")} {
		b, err := os.ReadFile(filepath.Join(root, name))
		if err == nil {
			return string(b), nil
		}
	}
	return "", os.ErrNotExist
}
