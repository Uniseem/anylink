package agent

import (
	"fmt"
	"os"
	"path/filepath"
)

// AcquireLock creates an exclusive agent process lock (§16.2).
func AcquireLock(dataDir string) (*os.File, error) {
	root := dataDir
	if root == "" {
		root = DefaultDataDir
	}
	if err := os.MkdirAll(filepath.Join(root, "state"), 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(root, "state", "agent.lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("agent: already running")
	}
	return f, nil
}
