// Package sqlite opens the controller DB with §17.1 pragmas and migration 1 (T08).
package sqlite

import (
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

//go:embed migrations/0001_init.sql
var migrations embed.FS

const SchemaVersion = 1

// DB wraps a single-writer controller database.
type DB struct {
	SQL  *sql.DB
	Path string
}

// Open creates or opens path, applies migration 1 if needed, runs quick_check.
func Open(path string) (*DB, error) {
	if dir := filepath.Dir(path); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	sqlDB, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	sqlDB.SetMaxOpenConns(1)
	d := &DB{SQL: sqlDB, Path: path}
	if err := d.applyPragmas(); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	if err := d.migrate(); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	if err := d.QuickCheck(); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	return d, nil
}

func (d *DB) Close() error { return d.SQL.Close() }

func (d *DB) applyPragmas() error {
	if _, err := d.SQL.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		return err
	}
	var mode string
	if err := d.SQL.QueryRow(`PRAGMA journal_mode = WAL`).Scan(&mode); err != nil {
		return err
	}
	if strings.ToLower(mode) != "wal" {
		return fmt.Errorf("sqlite: journal_mode=%s want wal", mode)
	}
	if _, err := d.SQL.Exec(`PRAGMA synchronous = FULL`); err != nil {
		return err
	}
	if _, err := d.SQL.Exec(`PRAGMA busy_timeout = 5000`); err != nil {
		return err
	}
	if _, err := d.SQL.Exec(`PRAGMA trusted_schema = OFF`); err != nil {
		return err
	}
	var fk int
	if err := d.SQL.QueryRow(`PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		return fmt.Errorf("sqlite: foreign_keys not ON")
	}
	return nil
}

func (d *DB) migrate() error {
	var ver string
	err := d.SQL.QueryRow(`SELECT value FROM settings WHERE key='schema_version'`).Scan(&ver)
	if err == nil && ver == fmt.Sprintf("%d", SchemaVersion) {
		return nil
	}
	needApply := errors.Is(err, sql.ErrNoRows)
	if err != nil && !needApply {
		var n int
		qerr := d.SQL.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='settings'`).Scan(&n)
		if qerr != nil {
			return qerr
		}
		if n == 0 {
			needApply = true
		} else {
			return err
		}
	}
	if !needApply && ver == fmt.Sprintf("%d", SchemaVersion) {
		return nil
	}
	sqlBytes, err := migrations.ReadFile("migrations/0001_init.sql")
	if err != nil {
		return err
	}
	if _, err := d.SQL.Exec(`PRAGMA foreign_keys = OFF`); err != nil {
		return err
	}
	if _, err := d.SQL.Exec(string(sqlBytes)); err != nil {
		return fmt.Errorf("sqlite: apply migration 1: %w", err)
	}
	if _, err := d.SQL.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		return err
	}
	if _, err := d.SQL.Exec(
		`INSERT INTO settings(key,value) VALUES('schema_version',?)
		 ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
		fmt.Sprintf("%d", SchemaVersion),
	); err != nil {
		return err
	}
	if err := d.IntegrityCheck(); err != nil {
		return err
	}
	return d.ForeignKeyCheck()
}

func (d *DB) QuickCheck() error {
	var r string
	if err := d.SQL.QueryRow(`PRAGMA quick_check`).Scan(&r); err != nil {
		return err
	}
	if r != "ok" {
		return fmt.Errorf("sqlite: quick_check: %s", r)
	}
	return nil
}

func (d *DB) IntegrityCheck() error {
	var r string
	if err := d.SQL.QueryRow(`PRAGMA integrity_check`).Scan(&r); err != nil {
		return err
	}
	if r != "ok" {
		return fmt.Errorf("sqlite: integrity_check: %s", r)
	}
	return nil
}

func (d *DB) ForeignKeyCheck() error {
	rows, err := d.SQL.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	if rows.Next() {
		var table string
		var rowid int64
		var parent string
		var fkid int
		_ = rows.Scan(&table, &rowid, &parent, &fkid)
		return fmt.Errorf("sqlite: foreign_key_check failed: %s rowid=%d parent=%s", table, rowid, parent)
	}
	return rows.Err()
}

// Backup writes a consistent copy to destPath via VACUUM INTO.
func (d *DB) Backup(destPath string) error {
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return err
	}
	if _, err := d.SQL.Exec(`VACUUM INTO ?`, destPath); err != nil {
		return fmt.Errorf("sqlite: vacuum into: %w", err)
	}
	return nil
}

// RestoreFrom opens a backup file as a new DB path (copy then Open).
func RestoreFrom(backupPath, destPath string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return nil, err
	}
	src, err := os.Open(backupPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = src.Close() }()
	dst, err := os.Create(destPath)
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		return nil, err
	}
	if err := dst.Close(); err != nil {
		return nil, err
	}
	return Open(destPath)
}
