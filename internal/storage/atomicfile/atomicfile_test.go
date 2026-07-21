package atomicfile_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"anylink/internal/storage/atomicfile"
)

func TestWriteHappyPath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "active.ref")
	if err := atomicfile.Write(path, []byte("42\n"), atomicfile.Hooks{}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != "42\n" {
		t.Fatalf("%q %v", b, err)
	}
}

func TestFaultAfterFsyncTempNoFinal(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "transaction.json")
	boom := errors.New("inject fsync_temp")
	err := atomicfile.Write(path, []byte(`{"phase":"prepared"}`), atomicfile.Hooks{
		AfterFsyncTemp: func(string) error { return boom },
	})
	if !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("final must not exist after failed durability step")
	}
}

func TestFaultAfterRenameReportsError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "transaction.json")
	boom := errors.New("inject after rename")
	err := atomicfile.Write(path, []byte(`{"phase":"prepared"}`), atomicfile.Hooks{
		AfterRename: func(_, _ string) error { return boom },
	})
	if !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
	// Rename already happened; caller must treat as uncertain and recover by reading.
	// Write must still return error (no false success).
	if _, err := os.Stat(path); err != nil {
		t.Fatal("file present after rename; error still required")
	}
}

func TestFaultAfterFsyncDirNoFalseSuccess(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "active.ref")
	boom := errors.New("inject fsync_dir")
	err := atomicfile.Write(path, []byte("7"), atomicfile.Hooks{
		AfterFsyncDir: func(string) error { return boom },
	})
	if !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
}
