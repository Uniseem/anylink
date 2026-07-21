package sqlite_test

import (
	"path/filepath"
	"testing"

	"anylink/internal/storage/sqlite"
)

func TestOpenMigrateIntegrity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "control.db")
	db, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.IntegrityCheck(); err != nil {
		t.Fatal(err)
	}
	if err := db.ForeignKeyCheck(); err != nil {
		t.Fatal(err)
	}
	// Re-open should not re-apply destructively.
	_ = db.Close()
	db2, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db2.Close() })
	var ver string
	if err := db2.SQL.QueryRow(`SELECT value FROM settings WHERE key='schema_version'`).Scan(&ver); err != nil || ver != "1" {
		t.Fatalf("%q %v", ver, err)
	}
}

func TestBackupRestore(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "control.db")
	db, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO settings(key,value) VALUES('k','v')`); err != nil {
		t.Fatal(err)
	}
	bak := filepath.Join(dir, "backup.db")
	if err := db.Backup(bak); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	restored := filepath.Join(dir, "restored.db")
	db2, err := sqlite.RestoreFrom(bak, restored)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db2.Close() })
	var v string
	if err := db2.SQL.QueryRow(`SELECT value FROM settings WHERE key='k'`).Scan(&v); err != nil || v != "v" {
		t.Fatalf("%q %v", v, err)
	}
}
