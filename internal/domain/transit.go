package domain

import "github.com/FengYuchen1314/anylink/internal/apperror"

// NodeTreeRole describes membership role in one logical network tree.
type NodeTreeRole int

const (
	NodeNotMember NodeTreeRole = iota
	NodeLeaf
	NodeTransit
)

// TreeRoleForNode returns leaf/transit/non-member for node in a network edge set.
func TreeRoleForNode(nodeID NodeID, members []NodeID, edges []UndirectedEdge) NodeTreeRole {
	memberSet := map[NodeID]struct{}{}
	for _, id := range members {
		memberSet[id] = struct{}{}
	}
	if _, ok := memberSet[nodeID]; !ok {
		return NodeNotMember
	}
	degree := 0
	for _, e := range edges {
		if e.A == nodeID || e.B == nodeID {
			degree++
		}
	}
	if degree <= 1 {
		return NodeLeaf
	}
	return NodeTransit
}

// ValidateNodeDeletion rejects deleting transit members or active network members (§13.1).
func ValidateNodeDeletion(nodeID NodeID, networks []LogicalNetwork, membersByNet map[LogicalNetworkID][]Member, edgesByNet map[LogicalNetworkID][]UndirectedEdge) error {
	for _, net := range networks {
		if net.State != NetworkActive && net.State != NetworkDraft && net.State != NetworkActivating {
			continue
		}
		var memberIDs []NodeID
		for _, m := range membersByNet[net.ID] {
			if m.IsLive() {
				memberIDs = append(memberIDs, m.NodeID)
			}
		}
		role := TreeRoleForNode(nodeID, memberIDs, edgesByNet[net.ID])
		switch role {
		case NodeTransit:
			return codedError{Code: apperror.NodeIsTransit, Msg: "cannot delete transit node"}
		case NodeLeaf:
			return codedError{Code: apperror.RemoveLeafOnly, Msg: "remove leaf from network first"}
		}
	}
	return nil
}

// BuildEdgesForNetwork maps live edges to undirected adjacency.
func BuildEdgesForNetwork(memberSet map[NodeID]struct{}, links []PhysicalLink, edgeIDs []PhysicalLinkID) ([]UndirectedEdge, error) {
	return BuildUndirectedEdgesFromLinks(memberSet, links, edgeIDs)
}
