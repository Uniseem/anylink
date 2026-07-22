package sqlite_test

import (
	"path/filepath"
	"testing"

	"github.com/FengYuchen1314/anylink/internal/storage/sqlite"
)

func TestOpenMigratesSchema(t *testing.T) {
	dir := t.TempDir()
	db, err := sqlite.Open(filepath.Join(dir, "wiremesh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='nodes'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("nodes table: %d %v", n, err)
	}
	var ver int
	if err := db.QueryRow(`SELECT version FROM schema_migrations ORDER BY version DESC LIMIT 1`).Scan(&ver); err != nil || ver < 1 {
		t.Fatalf("migration version: %d %v", ver, err)
	}
	var fk int
	if err := db.QueryRow(`PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys: %d %v", fk, err)
	}
}
