package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/FengYuchen1314/anylink/internal/domain"
)

// GetPhysicalLink loads one link.
func (s *Store) GetPhysicalLink(ctx context.Context, id domain.PhysicalLinkID) (*domain.PhysicalLink, error) {
	row := s.DB.QueryRowContext(ctx, `SELECT
		id, name, initiator_node_id, listener_node_id, endpoint_host, endpoint_port,
		persistent_keepalive, mtu, state, last_handshake, created_at, deleted_at
		FROM physical_links WHERE id=?`, id)
	return scanLink(row)
}

// UpdatePhysicalLinkState updates link state.
func (s *Store) UpdatePhysicalLinkState(ctx context.Context, tx *sql.Tx, id domain.PhysicalLinkID, state domain.PhysicalLinkState) error {
	_, err := exec(ctx, tx, s.DB, `UPDATE physical_links SET state=? WHERE id=? AND deleted_at IS NULL`, state, id)
	return err
}

// UpdatePhysicalLinkEndpoint updates listener endpoint (§8).
func (s *Store) UpdatePhysicalLinkEndpoint(ctx context.Context, tx *sql.Tx, id domain.PhysicalLinkID, ep domain.Endpoint) error {
	_, err := exec(ctx, tx, s.DB, `UPDATE physical_links SET endpoint_host=?, endpoint_port=? WHERE id=? AND deleted_at IS NULL`,
		ep.Host, ep.Port, id)
	return err
}

// SoftDeletePhysicalLink marks link deleted.
func (s *Store) SoftDeletePhysicalLink(ctx context.Context, tx *sql.Tx, id domain.PhysicalLinkID, now time.Time) error {
	_, err := exec(ctx, tx, s.DB, `UPDATE physical_links SET state=?, deleted_at=? WHERE id=? AND deleted_at IS NULL`,
		domain.LinkDeleted, now.UTC().Format(time.RFC3339), id)
	return err
}

// InsertLogicalNetwork creates a draft network.
func (s *Store) InsertLogicalNetwork(ctx context.Context, tx *sql.Tx, n domain.LogicalNetwork) error {
	var deleted any
	if n.DeletedAt != nil {
		deleted = n.DeletedAt.UTC().Format(time.RFC3339)
	}
	_, err := exec(ctx, tx, s.DB, `INSERT INTO logical_networks (
		id, name, cidr, display_color, description, state, revision, created_at, deleted_at
	) VALUES (?,?,?,?,?,?,?,?,?)`,
		n.ID, n.Name, n.CIDR, n.DisplayColor, n.Description, n.State, n.Revision,
		n.CreatedAt.UTC().Format(time.RFC3339), deleted)
	return err
}

// GetLogicalNetwork loads network by id.
func (s *Store) GetLogicalNetwork(ctx context.Context, id domain.LogicalNetworkID) (*domain.LogicalNetwork, error) {
	row := s.DB.QueryRowContext(ctx, `SELECT id, name, cidr, display_color, description, state, revision, created_at, deleted_at
		FROM logical_networks WHERE id=?`, id)
	return scanLogicalNetwork(row)
}

// ListLogicalNetworks returns non-deleted networks.
func (s *Store) ListLogicalNetworks(ctx context.Context) ([]domain.LogicalNetwork, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, name, cidr, display_color, description, state, revision, created_at, deleted_at
		FROM logical_networks WHERE deleted_at IS NULL ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.LogicalNetwork
	for rows.Next() {
		n, err := scanLogicalNetwork(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *n)
	}
	return out, rows.Err()
}

// ListActiveLogicalNetworks returns active networks.
func (s *Store) ListActiveLogicalNetworks(ctx context.Context) ([]domain.LogicalNetwork, error) {
	all, err := s.ListLogicalNetworks(ctx)
	if err != nil {
		return nil, err
	}
	var out []domain.LogicalNetwork
	for _, n := range all {
		if n.State == domain.NetworkActive {
			out = append(out, n)
		}
	}
	return out, nil
}

func scanLogicalNetwork(r rowScanner) (*domain.LogicalNetwork, error) {
	var n domain.LogicalNetwork
	var st string
	var created string
	var deleted sql.NullString
	if err := r.Scan(&n.ID, &n.Name, &n.CIDR, &n.DisplayColor, &n.Description, &st, &n.Revision, &created, &deleted); err != nil {
		return nil, err
	}
	pst, err := domain.ParseLogicalNetworkState(st)
	if err != nil {
		return nil, err
	}
	n.State = pst
	n.CreatedAt, _ = time.Parse(time.RFC3339, created)
	if deleted.Valid {
		t, _ := time.Parse(time.RFC3339, deleted.String)
		n.DeletedAt = &t
	}
	return &n, nil
}

// InsertMember adds a network member.
func (s *Store) InsertMember(ctx context.Context, tx *sql.Tx, m domain.Member) error {
	_, err := exec(ctx, tx, s.DB, `INSERT INTO logical_network_members (
		logical_network_id, node_id, overlay_ip, joined_at, removed_at
	) VALUES (?,?,?,?,?)`,
		m.NetworkID, m.NodeID, m.OverlayIP, m.JoinedAt.UTC().Format(time.RFC3339), nil)
	return err
}

// UpsertMember adds a member or reactivates a previously removed membership.
func (s *Store) UpsertMember(ctx context.Context, tx *sql.Tx, m domain.Member) error {
	_, err := exec(ctx, tx, s.DB, `INSERT INTO logical_network_members (
		logical_network_id, node_id, overlay_ip, joined_at, removed_at
	) VALUES (?,?,?,?,NULL)
	ON CONFLICT(logical_network_id, node_id) DO UPDATE SET
		overlay_ip=excluded.overlay_ip, joined_at=excluded.joined_at, removed_at=NULL`,
		m.NetworkID, m.NodeID, m.OverlayIP, m.JoinedAt.UTC().Format(time.RFC3339))
	return err
}

// ListLiveMembers returns active members for a network.
func (s *Store) ListLiveMembers(ctx context.Context, netID domain.LogicalNetworkID) ([]domain.Member, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT logical_network_id, node_id, overlay_ip, joined_at, removed_at
		FROM logical_network_members WHERE logical_network_id=? AND removed_at IS NULL`, netID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanMembers(rows)
}

func scanMembers(rows *sql.Rows) ([]domain.Member, error) {
	var out []domain.Member
	for rows.Next() {
		var m domain.Member
		var joined string
		var removed sql.NullString
		if err := rows.Scan(&m.NetworkID, &m.NodeID, &m.OverlayIP, &joined, &removed); err != nil {
			return nil, err
		}
		m.JoinedAt, _ = time.Parse(time.RFC3339, joined)
		if removed.Valid {
			t, _ := time.Parse(time.RFC3339, removed.String)
			m.RemovedAt = &t
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// InsertEdge binds physical link to network.
func (s *Store) InsertEdge(ctx context.Context, tx *sql.Tx, e domain.Edge) error {
	_, err := exec(ctx, tx, s.DB, `INSERT INTO logical_network_edges (
		logical_network_id, physical_link_id, added_at, removed_at
	) VALUES (?,?,?,?)`,
		e.NetworkID, e.PhysicalLinkID, e.AddedAt.UTC().Format(time.RFC3339), nil)
	return err
}

// UpsertEdge adds an edge or reactivates a previously removed edge.
func (s *Store) UpsertEdge(ctx context.Context, tx *sql.Tx, e domain.Edge) error {
	_, err := exec(ctx, tx, s.DB, `INSERT INTO logical_network_edges (
		logical_network_id, physical_link_id, added_at, removed_at
	) VALUES (?,?,?,NULL)
	ON CONFLICT(logical_network_id, physical_link_id) DO UPDATE SET
		added_at=excluded.added_at, removed_at=NULL`,
		e.NetworkID, e.PhysicalLinkID, e.AddedAt.UTC().Format(time.RFC3339))
	return err
}

// ListLiveEdges returns active edges.
func (s *Store) ListLiveEdges(ctx context.Context, netID domain.LogicalNetworkID) ([]domain.Edge, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT logical_network_id, physical_link_id, added_at, removed_at
		FROM logical_network_edges WHERE logical_network_id=? AND removed_at IS NULL`, netID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.Edge
	for rows.Next() {
		var e domain.Edge
		var added string
		var removed sql.NullString
		if err := rows.Scan(&e.NetworkID, &e.PhysicalLinkID, &added, &removed); err != nil {
			return nil, err
		}
		e.AddedAt, _ = time.Parse(time.RFC3339, added)
		if removed.Valid {
			t, _ := time.Parse(time.RFC3339, removed.String)
			e.RemovedAt = &t
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// UsedOverlayHosts returns allocated overlay host addresses in cidr.
func (s *Store) UsedOverlayHosts(ctx context.Context, cidr string) (map[string]struct{}, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT overlay_ip FROM logical_network_members m
		JOIN logical_networks n ON n.id=m.logical_network_id
		WHERE n.cidr=? AND m.removed_at IS NULL`, cidr)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]struct{}{}
	for rows.Next() {
		var ip string
		if err := rows.Scan(&ip); err != nil {
			return nil, err
		}
		if i := len(ip); i > 0 {
			if j := len(ip) - 3; j > 0 && ip[j:] == "/32" {
				out[ip[:j]] = struct{}{}
			}
		}
	}
	return out, nil
}

// CIDRInUse checks overlapping network cidr uniqueness.
func (s *Store) CIDRInUse(ctx context.Context, cidr string, exclude domain.LogicalNetworkID) (bool, error) {
	var n int
	q := `SELECT COUNT(1) FROM logical_networks WHERE cidr=? AND deleted_at IS NULL`
	args := []any{cidr}
	if exclude != "" {
		q += ` AND id<>?`
		args = append(args, exclude)
	}
	err := s.DB.QueryRowContext(ctx, q, args...).Scan(&n)
	return n > 0, err
}

// UpdateLogicalNetworkState sets network state.
func (s *Store) UpdateLogicalNetworkState(ctx context.Context, tx *sql.Tx, id domain.LogicalNetworkID, state domain.LogicalNetworkState) error {
	_, err := exec(ctx, tx, s.DB, `UPDATE logical_networks SET state=? WHERE id=? AND deleted_at IS NULL`, state, id)
	return err
}

// SoftDeleteLogicalNetwork marks a network deleted (state + deleted_at).
func (s *Store) SoftDeleteLogicalNetwork(ctx context.Context, tx *sql.Tx, id domain.LogicalNetworkID, now time.Time) error {
	_, err := exec(ctx, tx, s.DB, `UPDATE logical_networks SET state=?, deleted_at=? WHERE id=? AND deleted_at IS NULL`,
		domain.NetworkDeleted, now.UTC().Format(time.RFC3339), id)
	return err
}

// RestoreLogicalNetwork clears deleted_at and restores prior state after a failed delete op start.
func (s *Store) RestoreLogicalNetwork(ctx context.Context, tx *sql.Tx, id domain.LogicalNetworkID, state domain.LogicalNetworkState) error {
	_, err := exec(ctx, tx, s.DB, `UPDATE logical_networks SET state=?, deleted_at=NULL WHERE id=?`, state, id)
	return err
}

// FinalizeLogicalNetworkDelete atomically retires a network and its topology.
// It returns the formerly referenced links so their in-use state can be
// recalculated after the transaction commits.
func (s *Store) FinalizeLogicalNetworkDelete(ctx context.Context, id domain.LogicalNetworkID, now time.Time) ([]domain.PhysicalLinkID, error) {
	var linkIDs []domain.PhysicalLinkID
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT physical_link_id FROM logical_network_edges
			WHERE logical_network_id=? AND removed_at IS NULL`, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var linkID domain.PhysicalLinkID
			if err := rows.Scan(&linkID); err != nil {
				_ = rows.Close()
				return err
			}
			linkIDs = append(linkIDs, linkID)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		ts := now.UTC().Format(time.RFC3339)
		if _, err := tx.ExecContext(ctx, `UPDATE logical_network_members SET removed_at=?
			WHERE logical_network_id=? AND removed_at IS NULL`, ts, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE logical_network_edges SET removed_at=?
			WHERE logical_network_id=? AND removed_at IS NULL`, ts, id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE logical_networks SET state=?, deleted_at=? WHERE id=?`,
			domain.NetworkDeleted, ts, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return linkIDs, nil
}

// PublishCompiledConfigs stores compiled configs and bumps desired version (T10/T11).
func (s *Store) PublishCompiledConfigs(ctx context.Context, configs map[domain.NodeID]*domain.DesiredConfig) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		now := time.Now().UTC()
		for nodeID, cfg := range configs {
			raw, err := json.Marshal(cfg)
			if err != nil {
				return err
			}
			if err := s.insertNodeConfig(ctx, tx, nodeID, cfg.ConfigVersion, string(raw), cfg.ConfigHash, string(domain.ConfigActive), now); err != nil {
				return err
			}
			_, err = exec(ctx, tx, s.DB, `UPDATE nodes SET desired_config_version=? WHERE id=?`, cfg.ConfigVersion, nodeID)
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// NextConfigVersion returns max(desired, applied)+1 for node.
func (s *Store) NextConfigVersion(ctx context.Context, id domain.NodeID) (int64, error) {
	var desired, applied int64
	err := s.DB.QueryRowContext(ctx, `SELECT desired_config_version, applied_config_version FROM nodes WHERE id=?`, id).Scan(&desired, &applied)
	if err != nil {
		return 0, err
	}
	v := desired
	if applied > v {
		v = applied
	}
	return v + 1, nil
}

// BumpAllConfigVersions assigns monotonically increasing versions for compile pass.
func (s *Store) BumpAllConfigVersions(ctx context.Context, ids []domain.NodeID) (int64, error) {
	var maxV int64
	for _, id := range ids {
		v, err := s.NextConfigVersion(ctx, id)
		if err != nil {
			return 0, err
		}
		if v > maxV {
			maxV = v
		}
	}
	if maxV == 0 {
		maxV = 1
	}
	return maxV, nil
}

// InsertOperation creates operation row.
func (s *Store) InsertOperation(ctx context.Context, tx *sql.Tx, op domain.Operation) error {
	_, err := exec(ctx, tx, s.DB, `INSERT INTO operations (
		id, type, state, request_json, result_json, created_at, updated_at
	) VALUES (?,?,?,?,?,?,?)`,
		op.ID, op.Type, op.State, op.RequestJSON, op.ResultJSON,
		op.CreatedAt.UTC().Format(time.RFC3339), op.UpdatedAt.UTC().Format(time.RFC3339))
	return err
}

// UpdateOperationState updates operation.
func (s *Store) UpdateOperationState(ctx context.Context, tx *sql.Tx, id domain.OperationID, state domain.OperationState, resultJSON string) error {
	now := time.Now().UTC()
	_, err := exec(ctx, tx, s.DB, `UPDATE operations SET state=?, result_json=?, updated_at=? WHERE id=?`,
		state, resultJSON, now.UTC().Format(time.RFC3339), id)
	return err
}

// GetOperation loads operation.
func (s *Store) GetOperation(ctx context.Context, id domain.OperationID) (*domain.Operation, error) {
	row := s.DB.QueryRowContext(ctx, `SELECT id, type, state, request_json, result_json, created_at, updated_at FROM operations WHERE id=?`, id)
	var op domain.Operation
	var st string
	var created, updated string
	if err := row.Scan(&op.ID, &op.Type, &st, &op.RequestJSON, &op.ResultJSON, &created, &updated); err != nil {
		return nil, err
	}
	pst, err := domain.ParseOperationState(st)
	if err != nil {
		return nil, err
	}
	op.State = pst
	op.CreatedAt, _ = time.Parse(time.RFC3339, created)
	op.UpdatedAt, _ = time.Parse(time.RFC3339, updated)
	return &op, nil
}

// ListOperations returns recent operations.
func (s *Store) ListOperations(ctx context.Context, limit int) ([]domain.Operation, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, type, state, request_json, result_json, created_at, updated_at
		FROM operations ORDER BY created_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.Operation
	for rows.Next() {
		var op domain.Operation
		var st string
		var created, updated string
		if err := rows.Scan(&op.ID, &op.Type, &st, &op.RequestJSON, &op.ResultJSON, &created, &updated); err != nil {
			return nil, err
		}
		pst, err := domain.ParseOperationState(st)
		if err != nil {
			return nil, err
		}
		op.State = pst
		op.CreatedAt, _ = time.Parse(time.RFC3339, created)
		op.UpdatedAt, _ = time.Parse(time.RFC3339, updated)
		out = append(out, op)
	}
	return out, rows.Err()
}

// ListAuditEvents returns audit rows.
func (s *Store) ListAuditEvents(ctx context.Context, limit int) ([]AuditEvent, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, actor, action, target_type, target_id, payload_json, created_at
		FROM audit_events ORDER BY created_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []AuditEvent
	for rows.Next() {
		var ev AuditEvent
		var created string
		if err := rows.Scan(&ev.ID, &ev.Actor, &ev.Action, &ev.TargetType, &ev.TargetID, &ev.PayloadJSON, &created); err != nil {
			return nil, err
		}
		ev.CreatedAt, _ = time.Parse(time.RFC3339, created)
		out = append(out, ev)
	}
	return out, rows.Err()
}

// AuditEvent is a persisted audit row.
type AuditEvent struct {
	ID          string
	Actor       string
	Action      string
	TargetType  string
	TargetID    string
	PayloadJSON string
	CreatedAt   time.Time
}

// LoadCompileInput builds compiler input from DB state.
func (s *Store) LoadCompileInput(ctx context.Context, version int64) (map[domain.NodeID]domain.Node, map[domain.PhysicalLinkID]domain.PhysicalLink, []NetworkSpecBundle, []domain.ControllerEndpointRef, error) {
	nodes, err := s.ListLiveNodes(ctx)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	nodeMap := map[domain.NodeID]domain.Node{}
	for _, n := range nodes {
		nodeMap[n.ID] = n
	}
	links, err := s.ListLivePhysicalLinks(ctx)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	linkMap := map[domain.PhysicalLinkID]domain.PhysicalLink{}
	for _, l := range links {
		linkMap[l.ID] = l
	}
	networks, err := s.ListActiveLogicalNetworks(ctx)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	var bundles []NetworkSpecBundle
	for _, n := range networks {
		members, err := s.ListLiveMembers(ctx, n.ID)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		edges, err := s.ListLiveEdges(ctx, n.ID)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		var edgeIDs []domain.PhysicalLinkID
		for _, e := range edges {
			edgeIDs = append(edgeIDs, e.PhysicalLinkID)
		}
		bundles = append(bundles, NetworkSpecBundle{Network: n, Members: members, EdgeIDs: edgeIDs})
	}
	eps, err := s.ListControllerEndpoints(ctx)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	var refs []domain.ControllerEndpointRef
	for _, ep := range eps {
		if ep.State.IsUsableByAgent() {
			refs = append(refs, domain.ControllerEndpointRef{
				URL: ep.BaseURL(), Priority: ep.Priority, State: string(ep.State),
			})
		}
	}
	_ = version
	return nodeMap, linkMap, bundles, refs, nil
}

// RemoveNetworkMember soft-removes member and incident edges.
func (s *Store) RemoveNetworkMember(ctx context.Context, netID domain.LogicalNetworkID, nodeID domain.NodeID, now time.Time) error {
	ts := now.UTC().Format(time.RFC3339)
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := exec(ctx, tx, s.DB, `UPDATE logical_network_members SET removed_at=? WHERE logical_network_id=? AND node_id=? AND removed_at IS NULL`,
			ts, netID, nodeID); err != nil {
			return err
		}
		_, err := exec(ctx, tx, s.DB, `UPDATE logical_network_edges SET removed_at=?
			WHERE logical_network_id=? AND removed_at IS NULL AND physical_link_id IN (
				SELECT id FROM physical_links WHERE initiator_node_id=? OR listener_node_id=?
			)`, ts, netID, nodeID, nodeID)
		return err
	})
}

// RestoreNetworkMember restores a leaf membership and its single incident edge
// after a configuration operation is rolled back.
func (s *Store) RestoreNetworkMember(ctx context.Context, netID domain.LogicalNetworkID, nodeID domain.NodeID, linkID domain.PhysicalLinkID) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := exec(ctx, tx, s.DB, `UPDATE logical_network_members SET removed_at=NULL WHERE logical_network_id=? AND node_id=?`, netID, nodeID); err != nil {
			return err
		}
		_, err := exec(ctx, tx, s.DB, `UPDATE logical_network_edges SET removed_at=NULL WHERE logical_network_id=? AND physical_link_id=?`, netID, linkID)
		return err
	})
}

// NetworkSpecBundle groups network compile inputs.
type NetworkSpecBundle struct {
	Network domain.LogicalNetwork
	Members []domain.Member
	EdgeIDs []domain.PhysicalLinkID
}
