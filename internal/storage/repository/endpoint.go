package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/FengYuchen1314/anylink/internal/domain"
)

// InsertControllerEndpoint creates a controller HTTPS endpoint row.
func (s *Store) InsertControllerEndpoint(ctx context.Context, tx *sql.Tx, ep domain.ControllerEndpoint) error {
	var validated any
	if ep.ValidatedAt != nil {
		validated = ep.ValidatedAt.UTC().Format(time.RFC3339)
	}
	_, err := exec(ctx, tx, s.DB, `INSERT INTO controller_endpoints (
		id, scheme, host, port, priority, state, created_at, validated_at
	) VALUES (?,?,?,?,?,?,?,?)`,
		ep.ID, ep.Scheme, ep.Host, ep.Port, ep.Priority, ep.State,
		ep.CreatedAt.UTC().Format(time.RFC3339), validated)
	return err
}

// ListControllerEndpoints returns all endpoints ordered by priority.
func (s *Store) ListControllerEndpoints(ctx context.Context) ([]domain.ControllerEndpoint, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, scheme, host, port, priority, state, created_at, validated_at
		FROM controller_endpoints ORDER BY priority`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.ControllerEndpoint
	for rows.Next() {
		var ep domain.ControllerEndpoint
		var st string
		var created string
		var validated sql.NullString
		if err := rows.Scan(&ep.ID, &ep.Scheme, &ep.Host, &ep.Port, &ep.Priority, &st, &created, &validated); err != nil {
			return nil, err
		}
		pst, err := domain.ParseControllerEndpointState(st)
		if err != nil {
			return nil, err
		}
		ep.State = pst
		ep.CreatedAt, _ = time.Parse(time.RFC3339, created)
		if validated.Valid {
			t, _ := time.Parse(time.RFC3339, validated.String)
			ep.ValidatedAt = &t
		}
		out = append(out, ep)
	}
	return out, rows.Err()
}

// GetControllerEndpoint loads one endpoint.
func (s *Store) GetControllerEndpoint(ctx context.Context, id domain.ControllerEndpointID) (*domain.ControllerEndpoint, error) {
	row := s.DB.QueryRowContext(ctx, `SELECT id, scheme, host, port, priority, state, created_at, validated_at
		FROM controller_endpoints WHERE id=?`, id)
	var ep domain.ControllerEndpoint
	var st string
	var created string
	var validated sql.NullString
	if err := row.Scan(&ep.ID, &ep.Scheme, &ep.Host, &ep.Port, &ep.Priority, &st, &created, &validated); err != nil {
		return nil, err
	}
	pst, err := domain.ParseControllerEndpointState(st)
	if err != nil {
		return nil, err
	}
	ep.State = pst
	ep.CreatedAt, _ = time.Parse(time.RFC3339, created)
	if validated.Valid {
		t, _ := time.Parse(time.RFC3339, validated.String)
		ep.ValidatedAt = &t
	}
	return &ep, nil
}

// ValidateControllerEndpoint marks candidate validated (T13 probe ack).
func (s *Store) ValidateControllerEndpoint(ctx context.Context, id domain.ControllerEndpointID, now time.Time) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE controller_endpoints SET validated_at=? WHERE id=?`,
		now.UTC().Format(time.RFC3339), id)
	return err
}

// PromoteControllerEndpoint sets primary and demotes previous primary to fallback.
func (s *Store) PromoteControllerEndpoint(ctx context.Context, id domain.ControllerEndpointID) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		_, err := exec(ctx, tx, s.DB, `UPDATE controller_endpoints SET state=? WHERE state=?`,
			domain.EndpointActiveFallback, domain.EndpointActivePrimary)
		if err != nil {
			return err
		}
		_, err = exec(ctx, tx, s.DB, `UPDATE controller_endpoints SET state=? WHERE id=?`,
			domain.EndpointActivePrimary, id)
		return err
	})
}

// RestoreControllerEndpointStates rolls an endpoint lifecycle mutation back as
// one transaction when publishing the corresponding agent configuration fails.
func (s *Store) RestoreControllerEndpointStates(ctx context.Context, states map[domain.ControllerEndpointID]domain.ControllerEndpointState) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		for id, state := range states {
			if _, err := exec(ctx, tx, s.DB, `UPDATE controller_endpoints SET state=? WHERE id=?`, state, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// SetControllerEndpointState updates endpoint state.
func (s *Store) SetControllerEndpointState(ctx context.Context, id domain.ControllerEndpointID, state domain.ControllerEndpointState) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE controller_endpoints SET state=? WHERE id=?`, state, id)
	return err
}

// UpdatePrimaryControllerEndpointAddress repairs an unusable legacy primary
// address during controller upgrade. Normal endpoint changes use lifecycle APIs.
func (s *Store) UpdatePrimaryControllerEndpointAddress(ctx context.Context, scheme, host string, port uint16) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE controller_endpoints SET scheme=?, host=?, port=? WHERE state=?`,
		scheme, host, port, domain.EndpointActivePrimary)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("repository: expected one active primary endpoint, updated %d", n)
	}
	return nil
}
