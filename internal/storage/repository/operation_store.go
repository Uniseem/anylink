package repository

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/FengYuchen1314/anylink/internal/domain"
)

// LoadActiveDesiredConfigs returns current active config per live node.
func (s *Store) LoadActiveDesiredConfigs(ctx context.Context) (map[domain.NodeID]*domain.DesiredConfig, error) {
	nodes, err := s.ListLiveNodes(ctx)
	if err != nil {
		return nil, err
	}
	out := map[domain.NodeID]*domain.DesiredConfig{}
	for _, n := range nodes {
		ver := n.AppliedConfigVersion
		if ver == 0 {
			ver = n.DesiredConfigVersion
		}
		if ver == 0 {
			continue
		}
		raw, _, err := s.GetNodeConfig(ctx, n.ID, ver)
		if err != nil || len(raw) == 0 {
			continue
		}
		cfg, err := domain.ParseDesiredConfig(raw)
		if err != nil {
			return nil, err
		}
		out[n.ID] = cfg
	}
	return out, nil
}

// PreviousActiveConfigVersion returns the newest restore candidate below current.
// Prefers still-active rows, then superseded history (after a promote).
func (s *Store) PreviousActiveConfigVersion(ctx context.Context, nodeID domain.NodeID, current int64) (int64, error) {
	var prev int64
	err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(version),0) FROM node_configs
		WHERE node_id=? AND state=? AND version<?`, nodeID, domain.ConfigActive, current).Scan(&prev)
	if err != nil {
		return 0, err
	}
	if prev > 0 {
		return prev, nil
	}
	err = s.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(version),0) FROM node_configs
		WHERE node_id=? AND state=? AND version<?`, nodeID, domain.ConfigSuperseded, current).Scan(&prev)
	return prev, err
}

// RevertPreparedConfig drops prepared version and restores prior desired pointer.
func (s *Store) RevertPreparedConfig(ctx context.Context, tx *sql.Tx, nodeID domain.NodeID, preparedVersion int64) error {
	_, err := exec(ctx, tx, s.DB, `UPDATE node_configs SET state=? WHERE node_id=? AND version=?`,
		domain.ConfigFailed, nodeID, preparedVersion)
	if err != nil {
		return err
	}
	prev, err := s.PreviousActiveConfigVersion(ctx, nodeID, preparedVersion)
	if err != nil {
		return err
	}
	_, err = exec(ctx, tx, s.DB, `UPDATE nodes SET desired_config_version=? WHERE id=?`, prev, nodeID)
	return err
}

// UpdateOperationRequest replaces request_json (activation order patch).
func (s *Store) UpdateOperationRequest(ctx context.Context, id domain.OperationID, reqJSON string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE operations SET request_json=? WHERE id=?`, reqJSON, id)
	return err
}

// ParseOperationRequest unmarshals request_json into v.
func ParseOperationRequest(raw string, v any) error {
	return json.Unmarshal([]byte(raw), v)
}
