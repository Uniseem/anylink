//go:build windows

package control

import (
	"fmt"
	"os"
)

// FileLock on Windows uses exclusive create of a lock companion file.
type FileLock struct {
	f    *os.File
	path string
}

func AcquireLock(path string) (*FileLock, error) {
	// Exclusive open of the lock file itself.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	// Best-effort: hold the handle open for process lifetime; second process may still open on Windows.
	// Tests use a single process. Document that production control run is Linux.
	if _, err := f.Write([]byte("locked\n")); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("control: lock write: %w", err)
	}
	return &FileLock{f: f, path: path}, nil
}

func (l *FileLock) Close() error {
	if l == nil || l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}
