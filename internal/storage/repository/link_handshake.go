package repository

import (
	"context"
	"database/sql"
	"time"

	"github.com/FengYuchen1314/anylink/internal/domain"
)

// RecordLinkHandshakeAck records that node observed a successful handshake on link.
func (s *Store) RecordLinkHandshakeAck(ctx context.Context, linkID domain.PhysicalLinkID, nodeID domain.NodeID, at time.Time) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO physical_link_handshake_acks (physical_link_id, node_id, acked_at)
		VALUES (?,?,?) ON CONFLICT(physical_link_id, node_id) DO UPDATE SET acked_at=excluded.acked_at`,
		linkID, nodeID, at.UTC().Format(time.RFC3339))
	return err
}

// LinkHandshakeAcks returns nodes that reported handshake for a link.
func (s *Store) LinkHandshakeAcks(ctx context.Context, linkID domain.PhysicalLinkID) (map[domain.NodeID]time.Time, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT node_id, acked_at FROM physical_link_handshake_acks WHERE physical_link_id=?`, linkID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[domain.NodeID]time.Time{}
	for rows.Next() {
		var nodeID string
		var ts string
		if err := rows.Scan(&nodeID, &ts); err != nil {
			return nil, err
		}
		t, _ := time.Parse(time.RFC3339, ts)
		out[domain.NodeID(nodeID)] = t
	}
	return out, rows.Err()
}

// ClearLinkHandshakeAcks removes ack rows (e.g. on link delete).
func (s *Store) ClearLinkHandshakeAcks(ctx context.Context, tx *sql.Tx, linkID domain.PhysicalLinkID) error {
	_, err := exec(ctx, tx, s.DB, `DELETE FROM physical_link_handshake_acks WHERE physical_link_id=?`, linkID)
	return err
}

// UpdatePhysicalLinkLastHandshake sets last_handshake timestamp.
func (s *Store) UpdatePhysicalLinkLastHandshake(ctx context.Context, tx *sql.Tx, id domain.PhysicalLinkID, at time.Time) error {
	_, err := exec(ctx, tx, s.DB, `UPDATE physical_links SET last_handshake=? WHERE id=? AND deleted_at IS NULL`,
		at.UTC().Format(time.RFC3339), id)
	return err
}

// LinkReferencedByNetwork is true when a live network edge uses the link.
func (s *Store) LinkReferencedByNetwork(ctx context.Context, id domain.PhysicalLinkID) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM logical_network_edges
		WHERE physical_link_id=? AND removed_at IS NULL`, id).Scan(&n)
	return n > 0, err
}
