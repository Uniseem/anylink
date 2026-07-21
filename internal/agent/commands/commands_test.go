package commands_test

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"anylink/internal/agent/commands"
)

func TestInsertIdempotentAndConflict(t *testing.T) {
	db, err := commands.Open(filepath.Join(t.TempDir(), "commands.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	if err := db.InsertReceived("c1", "hash-a", "CONFIG_PREPARE", 1); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertReceived("c1", "hash-a", "CONFIG_PREPARE", 1); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertReceived("c1", "hash-b", "CONFIG_PREPARE", 1); err == nil {
		t.Fatal("expected hash conflict")
	}
	if err := db.SetState("c1", commands.StateSucceeded, "rh", `{"ok":true}`); err != nil {
		t.Fatal(err)
	}
	r, err := db.Get("c1")
	if err != nil || r.State != commands.StateSucceeded {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestCommitHookRollback(t *testing.T) {
	db, err := commands.Open(filepath.Join(t.TempDir(), "commands.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	boom := errors.New("before commit")
	err = db.WithCommitHook(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO command_records(
			command_id, request_hash, type, epoch, state, result_hash, result_json, created_at, updated_at
		) VALUES ('c2','h','T',1,'received','','{}',1,1)`)
		return err
	}, func() error { return boom })
	if !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
	r, err := db.Get("c2")
	if err != nil {
		t.Fatal(err)
	}
	if r != nil {
		t.Fatal("rolled back insert must not be visible")
	}
}
