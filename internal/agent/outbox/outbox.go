// Package outbox implements durable stop-and-wait reliable uplink (§8.8.1 / §33.2 / T06).
package outbox

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

// Item is one durable outbox row.
type Item struct {
	Seq           int64
	MsgType       string
	EnvelopeHash  string
	EnvelopeBytes []byte
	CreatedAt     int64
	LastSentAt    int64
	AttemptCount  int64
}

// DB is outbox.db with next_seq meta.
type DB struct {
	sql *sql.DB
	now func() int64
}

func Open(path string) (*DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, p := range []string{
		`PRAGMA journal_mode=WAL`,
		`PRAGMA synchronous=FULL`,
	} {
		if _, err := db.Exec(p); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	if _, err := db.Exec(`
CREATE TABLE IF NOT EXISTS meta (
  key TEXT PRIMARY KEY,
  value INTEGER NOT NULL
) STRICT;
CREATE TABLE IF NOT EXISTS outbox (
  seq            INTEGER PRIMARY KEY,
  msg_type       TEXT NOT NULL,
  envelope_hash  TEXT NOT NULL,
  envelope_bytes BLOB NOT NULL,
  created_at     INTEGER NOT NULL,
  last_sent_at   INTEGER NOT NULL DEFAULT 0,
  attempt_count  INTEGER NOT NULL DEFAULT 0
) STRICT;
`); err != nil {
		_ = db.Close()
		return nil, err
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM meta WHERE key='next_seq'`).Scan(&n); err != nil {
		_ = db.Close()
		return nil, err
	}
	if n == 0 {
		if _, err := db.Exec(`INSERT INTO meta(key,value) VALUES('next_seq',1)`); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	return &DB{sql: db, now: func() int64 { return time.Now().Unix() }}, nil
}

func (d *DB) Close() error { return d.sql.Close() }

// HashEnvelope returns sha256:<hex> for envelope bytes.
func HashEnvelope(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Enqueue assigns the next seq in one SQLite transaction (§8.8.1).
func (d *DB) Enqueue(msgType string, envelope []byte) (int64, error) {
	return d.EnqueueWithFault(msgType, envelope, nil)
}

// EnqueueWithFault is Enqueue but runs inject after INSERT/UPDATE and before Commit.
// If inject fails, Commit is skipped and success must not be claimed.
func (d *DB) EnqueueWithFault(msgType string, envelope []byte, inject func() error) (int64, error) {
	if len(envelope) == 0 {
		return 0, errors.New("outbox: empty envelope")
	}
	hash := HashEnvelope(envelope)
	now := d.now()
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var seq int64
	if err := tx.QueryRow(`SELECT value FROM meta WHERE key='next_seq'`).Scan(&seq); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`INSERT INTO outbox(seq,msg_type,envelope_hash,envelope_bytes,created_at,last_sent_at,attempt_count)
		VALUES(?,?,?,?,?,0,0)`, seq, msgType, hash, envelope, now); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`UPDATE meta SET value=? WHERE key='next_seq'`, seq+1); err != nil {
		return 0, err
	}
	if inject != nil {
		if err := inject(); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return seq, nil
}

// Peek returns the minimum-seq item (the only allowed in-flight message).
func (d *DB) Peek() (*Item, error) {
	var it Item
	err := d.sql.QueryRow(`SELECT seq,msg_type,envelope_hash,envelope_bytes,created_at,last_sent_at,attempt_count
		FROM outbox ORDER BY seq ASC LIMIT 1`).
		Scan(&it.Seq, &it.MsgType, &it.EnvelopeHash, &it.EnvelopeBytes, &it.CreatedAt, &it.LastSentAt, &it.AttemptCount)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &it, nil
}

// MarkSent updates attempt metadata for the head item.
func (d *DB) MarkSent(seq int64) error {
	now := d.now()
	res, err := d.sql.Exec(`UPDATE outbox SET last_sent_at=?, attempt_count=attempt_count+1 WHERE seq=?`, now, seq)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("outbox: missing seq %d", seq)
	}
	return nil
}

// Ack deletes seq only if it is still the minimum (stop-and-wait).
func (d *DB) Ack(seq int64) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var min sql.NullInt64
	if err := tx.QueryRow(`SELECT MIN(seq) FROM outbox`).Scan(&min); err != nil {
		return err
	}
	if !min.Valid || min.Int64 != seq {
		return fmt.Errorf("outbox: ack %d not head", seq)
	}
	if _, err := tx.Exec(`DELETE FROM outbox WHERE seq=?`, seq); err != nil {
		return err
	}
	return tx.Commit()
}

// Depth returns pending outbox size.
func (d *DB) Depth() (int, error) {
	var n int
	err := d.sql.QueryRow(`SELECT COUNT(*) FROM outbox`).Scan(&n)
	return n, err
}

// Transport is a fake/real uplink used by Sender tests.
type Transport interface {
	Send(envelope []byte) error
}

// Sender implements stop-and-wait: only head may be sent; identical bytes on retry.
type Sender struct {
	DB    *DB
	Xport Transport
}

func (s *Sender) Tick() error {
	it, err := s.DB.Peek()
	if err != nil || it == nil {
		return err
	}
	if err := s.Xport.Send(append([]byte(nil), it.EnvelopeBytes...)); err != nil {
		return err
	}
	return s.DB.MarkSent(it.Seq)
}

func (s *Sender) OnAck(seq int64) error {
	return s.DB.Ack(seq)
}
