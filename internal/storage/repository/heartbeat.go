package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/FengYuchen1314/anylink/internal/domain"
)

// RecordHeartbeat updates node liveness and applied config version (T04).
func (s *Store) RecordHeartbeat(ctx context.Context, id domain.NodeID, appliedVersion int64, agentVersion string, now time.Time) error {
	linked, err := s.nodeHasLiveLinks(ctx, id)
	if err != nil {
		return err
	}
	state := domain.NodeOnlineUnlinked
	if linked {
		state = domain.NodeOnlineLinked
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE nodes SET
		state=?, applied_config_version=?, agent_version=?, last_heartbeat_at=?
		WHERE id=? AND deleted_at IS NULL`,
		state, appliedVersion, agentVersion, now.UTC().Format(time.RFC3339), id)
	if err != nil {
		return err
	}
	updated, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if updated != 1 {
		return fmt.Errorf("repository: heartbeat node unavailable: %w", sql.ErrNoRows)
	}
	return nil
}

func (s *Store) nodeHasLiveLinks(ctx context.Context, id domain.NodeID) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM physical_links
		WHERE deleted_at IS NULL AND (initiator_node_id=? OR listener_node_id=?)`, id, id).Scan(&n)
	return n > 0, err
}

// GetNodeConfig returns the latest desired config JSON for a node, if any.
func (s *Store) GetNodeConfig(ctx context.Context, id domain.NodeID, version int64) ([]byte, string, error) {
	var cfg, hash string
	err := s.DB.QueryRowContext(ctx, `SELECT config_json, config_hash FROM node_configs
		WHERE node_id=? AND version=?`, id, version).Scan(&cfg, &hash)
	if err == sql.ErrNoRows {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	return []byte(cfg), hash, nil
}
