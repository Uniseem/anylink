// Package commands implements Agent commands.db idempotency records (§33.1 / T06).
package commands

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

type State string

const (
	StateReceived         State = "received"
	StateExecuting        State = "executing"
	StateSucceeded        State = "succeeded"
	StateFailedRetryable  State = "failed_retryable"
	StateFailedFinal      State = "failed_final"
)

// Record is one command_records row.
type Record struct {
	CommandID   string
	RequestHash string
	Type        string
	Epoch       int64
	State       State
	ResultHash  string
	ResultJSON  string
	CreatedAt   int64
	UpdatedAt   int64
}

// DB is a single-writer commands.db.
type DB struct {
	sql *sql.DB
	now func() int64
}

// Open opens or creates commands.db with WAL + synchronous FULL (§33.3).
func Open(path string) (*DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := applyPragmas(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := migrate(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &DB{sql: db, now: func() int64 { return time.Now().Unix() }}, nil
}

func applyPragmas(db *sql.DB) error {
	for _, p := range []string{
		`PRAGMA journal_mode=WAL`,
		`PRAGMA synchronous=FULL`,
		`PRAGMA foreign_keys=ON`,
	} {
		if _, err := db.Exec(p); err != nil {
			return fmt.Errorf("commands: %s: %w", p, err)
		}
	}
	return nil
}

func migrate(db *sql.DB) error {
	_, err := db.Exec(`
CREATE TABLE IF NOT EXISTS command_records (
  command_id      TEXT PRIMARY KEY,
  request_hash    TEXT NOT NULL,
  type            TEXT NOT NULL,
  epoch           INTEGER NOT NULL,
  state           TEXT NOT NULL CHECK(state IN (
                    'received','executing','succeeded',
                    'failed_retryable','failed_final')),
  result_hash     TEXT NOT NULL DEFAULT '',
  result_json     TEXT NOT NULL DEFAULT '{}',
  created_at      INTEGER NOT NULL,
  updated_at      INTEGER NOT NULL
) STRICT;
`)
	return err
}

func (d *DB) Close() error { return d.sql.Close() }

// InsertReceived inserts a new command in received state.
// Duplicate command_id with same request_hash is idempotent success.
// Same id different hash is a conflict error.
func (d *DB) InsertReceived(commandID, requestHash, typ string, epoch int64) error {
	now := d.now()
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var existing Record
	err = tx.QueryRow(`SELECT command_id, request_hash, state FROM command_records WHERE command_id=?`, commandID).
		Scan(&existing.CommandID, &existing.RequestHash, &existing.State)
	if err == nil {
		if existing.RequestHash != requestHash {
			return fmt.Errorf("commands: command_id %s hash conflict", commandID)
		}
		return tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = tx.Exec(`INSERT INTO command_records(
		command_id, request_hash, type, epoch, state, result_hash, result_json, created_at, updated_at
	) VALUES (?,?,?,?,?,?,?,?,?)`,
		commandID, requestHash, typ, epoch, StateReceived, "", "{}", now, now)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// SetState updates state/result. Must not mark succeeded before durable side effects
// (caller ordering); this helper only persists the record transition.
func (d *DB) SetState(commandID string, state State, resultHash, resultJSON string) error {
	now := d.now()
	res, err := d.sql.Exec(`UPDATE command_records SET state=?, result_hash=?, result_json=?, updated_at=? WHERE command_id=?`,
		state, resultHash, resultJSON, now, commandID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("commands: unknown command_id %s", commandID)
	}
	return nil
}

func (d *DB) Get(commandID string) (*Record, error) {
	var r Record
	err := d.sql.QueryRow(`SELECT command_id, request_hash, type, epoch, state, result_hash, result_json, created_at, updated_at
		FROM command_records WHERE command_id=?`, commandID).
		Scan(&r.CommandID, &r.RequestHash, &r.Type, &r.Epoch, &r.State, &r.ResultHash, &r.ResultJSON, &r.CreatedAt, &r.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// WithCommitHook runs fn inside a transaction; if afterExec returns error before Commit,
// the transaction is rolled back and success is not claimed.
func (d *DB) WithCommitHook(fn func(tx *sql.Tx) error, afterExecBeforeCommit func() error) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	if afterExecBeforeCommit != nil {
		if err := afterExecBeforeCommit(); err != nil {
			return err
		}
	}
	return tx.Commit()
}
