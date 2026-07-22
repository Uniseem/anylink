package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/FengYuchen1314/anylink/internal/domain"
)

// EnsureBaselineDesiredConfig stores config version 1 when node has none (T05).
func (s *Store) EnsureBaselineDesiredConfig(ctx context.Context, n *domain.Node) (*domain.DesiredConfig, error) {
	if n == nil || n.DesiredConfigVersion > 0 {
		return nil, nil
	}
	cfg := domain.BaselineDesiredConfig(string(n.ID), n.TransportIP, n.WGListenPort)
	raw, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	if err := s.WithTx(ctx, func(tx *sql.Tx) error {
		if err := s.insertNodeConfig(ctx, tx, n.ID, cfg.ConfigVersion, string(raw), cfg.ConfigHash, "active", now); err != nil {
			return err
		}
		_, err := exec(ctx, tx, s.DB, `UPDATE nodes SET desired_config_version=? WHERE id=?`, cfg.ConfigVersion, n.ID)
		return err
	}); err != nil {
		return nil, err
	}
	n.DesiredConfigVersion = cfg.ConfigVersion
	return cfg, nil
}

func (s *Store) insertNodeConfig(ctx context.Context, tx *sql.Tx, nodeID domain.NodeID, version int64, jsonBody, hash, state string, at time.Time) error {
	_, err := exec(ctx, tx, s.DB, `INSERT INTO node_configs (
		node_id, version, config_json, config_hash, state, created_at
	) VALUES (?,?,?,?,?,?)`,
		nodeID, version, jsonBody, hash, state, at.UTC().Format(time.RFC3339))
	return err
}

// PublishPreparedConfigs stores prepared configs and sets desired version (T11 PREPARE).
func (s *Store) PublishPreparedConfigs(ctx context.Context, configs map[domain.NodeID]*domain.DesiredConfig) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		return s.PublishPreparedConfigsTx(ctx, tx, configs)
	})
}

// PublishPreparedConfigsTx is the transactional form used when publishing must
// commit atomically with operation/participant inserts.
func (s *Store) PublishPreparedConfigsTx(ctx context.Context, tx *sql.Tx, configs map[domain.NodeID]*domain.DesiredConfig) error {
	now := time.Now().UTC()
	for nodeID, cfg := range configs {
		raw, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		if err := s.insertNodeConfig(ctx, tx, nodeID, cfg.ConfigVersion, string(raw), cfg.ConfigHash, string(domain.ConfigPrepared), now); err != nil {
			return err
		}
		if _, err = exec(ctx, tx, s.DB, `UPDATE nodes SET desired_config_version=? WHERE id=?`, cfg.ConfigVersion, nodeID); err != nil {
			return err
		}
	}
	return nil
}
