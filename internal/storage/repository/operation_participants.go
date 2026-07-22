package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/FengYuchen1314/anylink/internal/domain"
)

// InsertOperationParticipant tracks one node in an operation.
func (s *Store) InsertOperationParticipant(ctx context.Context, tx *sql.Tx, p domain.OperationParticipant) error {
	_, err := exec(ctx, tx, s.DB, `INSERT INTO operation_participants (
		operation_id, node_id, phase, error_code, updated_at
	) VALUES (?,?,?,?,?)`,
		p.OperationID, p.NodeID, p.Phase, p.ErrorCode, p.UpdatedAt.UTC().Format(time.RFC3339))
	return err
}

// EnsureNoOpenOperationsTx prevents a node from joining a second distributed
// operation before the parent operation is terminal. Participant phases such
// as committed and failed are deliberately still considered open here.
func (s *Store) EnsureNoOpenOperationsTx(ctx context.Context, tx *sql.Tx, nodeIDs []domain.NodeID) error {
	if tx == nil {
		return fmt.Errorf("repository: operation exclusivity check requires transaction")
	}
	for _, nodeID := range nodeIDs {
		var count int
		err := tx.QueryRowContext(ctx, `SELECT COUNT(1)
			FROM operation_participants p JOIN operations o ON o.id=p.operation_id
			WHERE p.node_id=? AND o.state NOT IN ('succeeded','rolled_back','failed')`, nodeID).Scan(&count)
		if err != nil {
			return err
		}
		if count > 0 {
			return fmt.Errorf("repository: node %s already participates in an open operation", nodeID)
		}
	}
	return nil
}

// UpdateParticipantPhase updates node progress in an operation.
func (s *Store) UpdateParticipantPhase(ctx context.Context, tx *sql.Tx, opID domain.OperationID, nodeID domain.NodeID, phase domain.ParticipantPhase, errCode string) error {
	now := time.Now().UTC()
	_, err := exec(ctx, tx, s.DB, `UPDATE operation_participants SET phase=?, error_code=?, updated_at=? WHERE operation_id=? AND node_id=?`,
		phase, errCode, now.Format(time.RFC3339), opID, nodeID)
	return err
}

// ListOperationParticipants returns participants for an operation.
func (s *Store) ListOperationParticipants(ctx context.Context, opID domain.OperationID) ([]domain.OperationParticipant, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT operation_id, node_id, phase, error_code, updated_at
		FROM operation_participants WHERE operation_id=?`, opID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.OperationParticipant
	for rows.Next() {
		var p domain.OperationParticipant
		var ph string
		var updated string
		var errCode sql.NullString
		if err := rows.Scan(&p.OperationID, &p.NodeID, &ph, &errCode, &updated); err != nil {
			return nil, err
		}
		p.Phase = domain.ParticipantPhase(ph)
		if errCode.Valid {
			p.ErrorCode = errCode.String
		}
		p.UpdatedAt, _ = time.Parse(time.RFC3339, updated)
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetOpenParticipantForNode returns active operation participant row, if any.
func (s *Store) GetOpenParticipantForNode(ctx context.Context, nodeID domain.NodeID) (*domain.Operation, *domain.OperationParticipant, error) {
	row := s.DB.QueryRowContext(ctx, `SELECT p.operation_id, p.node_id, p.phase, p.error_code, p.updated_at,
		o.type, o.state, o.request_json, o.result_json, o.created_at, o.updated_at
		FROM operation_participants p
		JOIN operations o ON o.id=p.operation_id
		WHERE p.node_id=? AND o.state NOT IN ('succeeded','rolled_back','failed')
		ORDER BY o.created_at DESC LIMIT 1`, nodeID)
	var p domain.OperationParticipant
	var op domain.Operation
	var ph, st string
	var errCode sql.NullString
	var updated, created, opUpdated string
	if err := row.Scan(&p.OperationID, &p.NodeID, &ph, &errCode, &updated,
		&op.Type, &st, &op.RequestJSON, &op.ResultJSON, &created, &opUpdated); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil, nil
		}
		return nil, nil, err
	}
	p.Phase = domain.ParticipantPhase(ph)
	if errCode.Valid {
		p.ErrorCode = errCode.String
	}
	p.UpdatedAt, _ = time.Parse(time.RFC3339, updated)
	op.ID = p.OperationID
	op.State, _ = domain.ParseOperationState(st)
	op.CreatedAt, _ = time.Parse(time.RFC3339, created)
	op.UpdatedAt, _ = time.Parse(time.RFC3339, opUpdated)
	return &op, &p, nil
}

// SupersedeNodeConfigs marks older active configs superseded.
func (s *Store) SupersedeNodeConfigs(ctx context.Context, tx *sql.Tx, nodeID domain.NodeID, keepVersion int64) error {
	_, err := exec(ctx, tx, s.DB, `UPDATE node_configs SET state=? WHERE node_id=? AND version<>? AND state=?`,
		domain.ConfigSuperseded, nodeID, keepVersion, domain.ConfigActive)
	return err
}

// PromoteNodeConfigState marks a prepared config active and updates node desired version.
func (s *Store) PromoteNodeConfigState(ctx context.Context, tx *sql.Tx, nodeID domain.NodeID, version int64) error {
	now := time.Now().UTC()
	if _, err := exec(ctx, tx, s.DB, `UPDATE node_configs SET state=? WHERE node_id=? AND version=?`,
		domain.ConfigActive, nodeID, version); err != nil {
		return err
	}
	if err := s.SupersedeNodeConfigs(ctx, tx, nodeID, version); err != nil {
		return err
	}
	_, err := exec(ctx, tx, s.DB, `UPDATE nodes SET desired_config_version=? WHERE id=?`, version, nodeID)
	_ = now
	return err
}
