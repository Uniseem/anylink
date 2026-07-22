package repository

import (
	"context"
	"time"

	"github.com/FengYuchen1314/anylink/internal/domain"
)

// NodeConfigRow is one config version summary.
type NodeConfigRow struct {
	Version    int64
	ConfigHash string
	State      domain.NodeConfigState
	CreatedAt  time.Time
}

// ListNodeConfigs returns config version history for a node.
func (s *Store) ListNodeConfigs(ctx context.Context, nodeID domain.NodeID) ([]NodeConfigRow, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT version, config_hash, state, created_at
		FROM node_configs WHERE node_id=? ORDER BY version DESC`, nodeID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []NodeConfigRow
	for rows.Next() {
		var r NodeConfigRow
		var st string
		var created string
		if err := rows.Scan(&r.Version, &r.ConfigHash, &st, &created); err != nil {
			return nil, err
		}
		r.State = domain.NodeConfigState(st)
		r.CreatedAt, _ = time.Parse(time.RFC3339, created)
		out = append(out, r)
	}
	return out, rows.Err()
}

// LoadNetworkTopologyForValidation loads members and edges for all live networks.
func (s *Store) LoadNetworkTopologyForValidation(ctx context.Context, nodeID domain.NodeID) ([]domain.LogicalNetwork, map[domain.LogicalNetworkID][]domain.Member, map[domain.LogicalNetworkID][]domain.UndirectedEdge, error) {
	nets, err := s.ListLogicalNetworks(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	links, err := s.ListLivePhysicalLinks(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	membersByNet := map[domain.LogicalNetworkID][]domain.Member{}
	edgesByNet := map[domain.LogicalNetworkID][]domain.UndirectedEdge{}
	for _, net := range nets {
		members, err := s.ListLiveMembers(ctx, net.ID)
		if err != nil {
			return nil, nil, nil, err
		}
		membersByNet[net.ID] = members
		edgeRows, err := s.ListLiveEdges(ctx, net.ID)
		if err != nil {
			return nil, nil, nil, err
		}
		memberSet := map[domain.NodeID]struct{}{}
		for _, m := range members {
			memberSet[m.NodeID] = struct{}{}
		}
		var edgeIDs []domain.PhysicalLinkID
		for _, e := range edgeRows {
			edgeIDs = append(edgeIDs, e.PhysicalLinkID)
		}
		undirected, err := domain.BuildUndirectedEdgesFromLinks(memberSet, links, edgeIDs)
		if err != nil {
			return nil, nil, nil, err
		}
		edgesByNet[net.ID] = undirected
	}
	_ = nodeID
	return nets, membersByNet, edgesByNet, nil
}
