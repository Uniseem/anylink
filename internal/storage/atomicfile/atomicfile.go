// Package atomicfile implements the mandatory durable write sequence (§15.2 / T06).
package atomicfile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Hooks allow fault injection at each durability step. A non-nil returned error
// aborts the sequence; Write must not report success after a failed step.
type Hooks struct {
	AfterWriteTemp func(tempPath string) error
	AfterFsyncTemp func(tempPath string) error
	AfterRename    func(tempPath, finalPath string) error
	AfterFsyncDir  func(dir string) error
}

// Write writes data to path using temp → fsync → rename → fsync(dir).
func Write(path string, data []byte, hooks Hooks) error {
	if path == "" {
		return errors.New("atomicfile: empty path")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("atomicfile: mkdir: %w", err)
	}
	base := filepath.Base(path)
	temp, err := os.CreateTemp(dir, "."+base+".tmp-*")
	if err != nil {
		return fmt.Errorf("atomicfile: create temp: %w", err)
	}
	tempPath := temp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = temp.Close()
			_ = os.Remove(tempPath)
		}
	}()

	if _, err := temp.Write(data); err != nil {
		return fmt.Errorf("atomicfile: write temp: %w", err)
	}
	if hooks.AfterWriteTemp != nil {
		if err := hooks.AfterWriteTemp(tempPath); err != nil {
			return err
		}
	}
	if err := temp.Sync(); err != nil {
		return fmt.Errorf("atomicfile: fsync temp: %w", err)
	}
	if hooks.AfterFsyncTemp != nil {
		if err := hooks.AfterFsyncTemp(tempPath); err != nil {
			return err
		}
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("atomicfile: close temp: %w", err)
	}
	cleanup = false // rename owns the file now; on rename failure remove temp

	if err := os.Rename(tempPath, path); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("atomicfile: rename: %w", err)
	}
	if hooks.AfterRename != nil {
		if err := hooks.AfterRename(tempPath, path); err != nil {
			return err
		}
	}
	if err := syncDir(dir); err != nil {
		return fmt.Errorf("atomicfile: fsync dir: %w", err)
	}
	if hooks.AfterFsyncDir != nil {
		if err := hooks.AfterFsyncDir(dir); err != nil {
			return err
		}
	}
	return nil
}

// ReplaceRef is an alias for Write used for active.ref / current.ref style pointers.
func ReplaceRef(path string, contents []byte, hooks Hooks) error {
	return Write(path, contents, hooks)
}
