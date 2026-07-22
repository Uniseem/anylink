//go:build !unix

package agent

import "os"

func lockFile(f *os.File) error {
	// Best-effort lock for non-Linux dev/test environments.
	return nil
}
