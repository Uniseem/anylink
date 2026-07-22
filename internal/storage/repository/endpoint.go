package repository

import (
	"context"
	"database/sql"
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
