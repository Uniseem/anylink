//go:build windows

package atomicfile

import "os"

func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	// Directory Sync is not uniformly supported on Windows; file Sync + rename
	// already ran. Treat directory Sync failure as best-effort after rename.
	_ = f.Sync()
	return nil
}
