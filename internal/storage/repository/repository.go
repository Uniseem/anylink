// Package repository persists domain entities (T02 / §19).
package repository

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/FengYuchen1314/anylink/internal/domain"
)

// Store wraps SQLite access for WireMesh entities.
type Store struct {
	DB *sql.DB
}

func New(db *sql.DB) *Store { return &Store{DB: db} }

// WithTx runs fn inside a transaction.
func (s *Store) WithTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// InsertNode creates a node row.
func (s *Store) InsertNode(ctx context.Context, tx *sql.Tx, n domain.Node) error {
	q := `INSERT INTO nodes (
		id, name, transport_ip, wg_public_key, wg_listen_port, state,
		desired_config_version, applied_config_version, created_at, deleted_at
	) VALUES (?,?,?,?,?,?,?,?,?,?)`
	var deleted any
	if n.DeletedAt != nil {
		deleted = n.DeletedAt.UTC().Format(time.RFC3339)
	}
	_, err := exec(ctx, tx, s.DB, q,
		n.ID, n.Name, n.TransportIP, n.WGPublicKey, n.WGListenPort, n.State,
		n.DesiredConfigVersion, n.AppliedConfigVersion,
		n.CreatedAt.UTC().Format(time.RFC3339), deleted,
	)
	return err
}

// GetNode loads a node by id.
func (s *Store) GetNode(ctx context.Context, id domain.NodeID) (*domain.Node, error) {
	row := s.DB.QueryRowContext(ctx, `SELECT
		id, name, transport_ip, wg_public_key, wg_listen_port, state,
		desired_config_version, applied_config_version, created_at, deleted_at
		FROM nodes WHERE id=?`, id)
	return scanNode(row)
}

// GetNodeTx loads a node through an existing transaction.
func (s *Store) GetNodeTx(ctx context.Context, tx *sql.Tx, id domain.NodeID) (*domain.Node, error) {
	if tx == nil {
		return s.GetNode(ctx, id)
	}
	row := tx.QueryRowContext(ctx, `SELECT
		id, name, transport_ip, wg_public_key, wg_listen_port, state,
		desired_config_version, applied_config_version, created_at, deleted_at
		FROM nodes WHERE id=?`, id)
	return scanNode(row)
}

// ListLiveNodes returns nodes without deleted_at.
func (s *Store) ListLiveNodes(ctx context.Context) ([]domain.Node, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT
		id, name, transport_ip, wg_public_key, wg_listen_port, state,
		desired_config_version, applied_config_version, created_at, deleted_at
		FROM nodes WHERE deleted_at IS NULL ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.Node
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *n)
	}
	return out, rows.Err()
}

// InsertPhysicalLink creates a link row; enforces live pair uniqueness via DB index.
func (s *Store) InsertPhysicalLink(ctx context.Context, tx *sql.Tx, l domain.PhysicalLink) error {
	q := `INSERT INTO physical_links (
		id, name, initiator_node_id, listener_node_id, endpoint_host, endpoint_port,
		persistent_keepalive, mtu, state, last_handshake, created_at, deleted_at
	) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`
	var mtu, deleted, hs any
	if l.MTU != nil {
		mtu = *l.MTU
	}
	if l.DeletedAt != nil {
		deleted = l.DeletedAt.UTC().Format(time.RFC3339)
	}
	if l.LastHandshake != nil {
		hs = l.LastHandshake.UTC().Format(time.RFC3339)
	}
	_, err := exec(ctx, tx, s.DB, q,
		l.ID, l.Name, l.InitiatorNodeID, l.ListenerNodeID,
		l.Endpoint.Host, l.Endpoint.Port, l.PersistentKeepalive, mtu, l.State, hs,
		l.CreatedAt.UTC().Format(time.RFC3339), deleted,
	)
	return err
}

// ListLivePhysicalLinks returns non-deleted links.
func (s *Store) ListLivePhysicalLinks(ctx context.Context) ([]domain.PhysicalLink, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT
		id, name, initiator_node_id, listener_node_id, endpoint_host, endpoint_port,
		persistent_keepalive, mtu, state, last_handshake, created_at, deleted_at
		FROM physical_links WHERE deleted_at IS NULL`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.PhysicalLink
	for rows.Next() {
		l, err := scanLink(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *l)
	}
	return out, rows.Err()
}

// InsertAudit writes an audit row (§19 audit_events).
func (s *Store) InsertAudit(ctx context.Context, tx *sql.Tx, id, actor, action, targetType, targetID, payload string, at time.Time) error {
	_, err := exec(ctx, tx, s.DB, `INSERT INTO audit_events (
		id, actor, action, target_type, target_id, payload_json, created_at
	) VALUES (?,?,?,?,?,?,?)`,
		id, actor, action, targetType, targetID, payload, at.UTC().Format(time.RFC3339))
	return err
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanNode(r rowScanner) (*domain.Node, error) {
	var n domain.Node
	var st string
	var created string
	var deleted sql.NullString
	if err := r.Scan(
		&n.ID, &n.Name, &n.TransportIP, &n.WGPublicKey, &n.WGListenPort, &st,
		&n.DesiredConfigVersion, &n.AppliedConfigVersion, &created, &deleted,
	); err != nil {
		return nil, err
	}
	pst, err := domain.ParseNodeState(st)
	if err != nil {
		return nil, err
	}
	n.State = pst
	n.CreatedAt, err = time.Parse(time.RFC3339, created)
	if err != nil {
		return nil, err
	}
	if deleted.Valid {
		t, err := time.Parse(time.RFC3339, deleted.String)
		if err != nil {
			return nil, err
		}
		n.DeletedAt = &t
	}
	return &n, nil
}

func scanLink(r rowScanner) (*domain.PhysicalLink, error) {
	var l domain.PhysicalLink
	var st string
	var created string
	var deleted, hs sql.NullString
	var mtu sql.NullInt64
	if err := r.Scan(
		&l.ID, &l.Name, &l.InitiatorNodeID, &l.ListenerNodeID,
		&l.Endpoint.Host, &l.Endpoint.Port, &l.PersistentKeepalive, &mtu, &st, &hs, &created, &deleted,
	); err != nil {
		return nil, err
	}
	pst, err := domain.ParsePhysicalLinkState(st)
	if err != nil {
		return nil, err
	}
	l.State = pst
	if mtu.Valid {
		v := uint16(mtu.Int64)
		l.MTU = &v
	}
	l.CreatedAt, err = time.Parse(time.RFC3339, created)
	if err != nil {
		return nil, err
	}
	if hs.Valid {
		t, err := time.Parse(time.RFC3339, hs.String)
		if err != nil {
			return nil, err
		}
		l.LastHandshake = &t
	}
	if deleted.Valid {
		t, err := time.Parse(time.RFC3339, deleted.String)
		if err != nil {
			return nil, err
		}
		l.DeletedAt = &t
	}
	return &l, nil
}

func (s *Store) UpdateNodeName(ctx context.Context, id domain.NodeID, name string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE nodes SET name=? WHERE id=? AND deleted_at IS NULL`, name, id)
	return err
}

// SoftDeleteNode marks node deleted.
func (s *Store) SoftDeleteNode(ctx context.Context, id domain.NodeID, now time.Time) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE nodes SET state=?, deleted_at=? WHERE id=? AND deleted_at IS NULL`,
		domain.NodeDeleted, now.UTC().Format(time.RFC3339), id)
	return err
}

func exec(ctx context.Context, tx *sql.Tx, db *sql.DB, q string, args ...any) (sql.Result, error) {
	if tx != nil {
		return tx.ExecContext(ctx, q, args...)
	}
	return db.ExecContext(ctx, q, args...)
}

func IsUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}
