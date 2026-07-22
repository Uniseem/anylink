package domain

import (
	"github.com/FengYuchen1314/anylink/internal/apperror"
)

// UndirectedEdge is one logical-network adjacency between two nodes.
type UndirectedEdge struct {
	A, B NodeID
}

// TreeSelectionInput validates a proposed logical network edge set (§9.3).
type TreeSelectionInput struct {
	MemberNodeIDs []NodeID
	Edges         []UndirectedEdge
}

// TreeValidationResult includes cycle path when invalid.
type TreeValidationResult struct {
	OK        bool
	Cycle     []NodeID
	ErrorCode string
	Message   string
}

// ValidateTreeSelection enforces |V|>=2, acyclic, |E|=|V|-1, connected (§9.3).
func ValidateTreeSelection(in TreeSelectionInput) TreeValidationResult {
	n := len(in.MemberNodeIDs)
	if n < 2 {
		return TreeValidationResult{
			OK: false, ErrorCode: apperror.NetworkTooSmall,
			Message: "at least two members required",
		}
	}
	index := map[NodeID]int{}
	for i, id := range in.MemberNodeIDs {
		index[id] = i
	}
	adj := make([][]int, n)
	for _, e := range in.Edges {
		ia, okA := index[e.A]
		ib, okB := index[e.B]
		if !okA || !okB || e.A == e.B {
			return TreeValidationResult{
				OK: false, ErrorCode: apperror.NetworkNotConnected,
				Message: "edge references unknown or duplicate node",
			}
		}
		adj[ia] = append(adj[ia], ib)
		adj[ib] = append(adj[ib], ia)
	}
	if cycle := findCycleUndirected(adj); len(cycle) > 0 {
		path := make([]NodeID, len(cycle))
		for i, idx := range cycle {
			path[i] = in.MemberNodeIDs[idx]
		}
		if len(path) > 0 {
			path = append(path, path[0])
		}
		return TreeValidationResult{
			OK: false, Cycle: path, ErrorCode: apperror.NetworkCycle,
			Message: "selected edges form a cycle",
		}
	}
	if len(in.Edges) != n-1 {
		return TreeValidationResult{
			OK: false, ErrorCode: apperror.NetworkNotConnected,
			Message: "edge count must equal node count minus one",
		}
	}
	if !isConnectedUnionFind(n, in.Edges, index) {
		return TreeValidationResult{
			OK: false, ErrorCode: apperror.NetworkNotConnected,
			Message: "selected edges are not connected",
		}
	}
	return TreeValidationResult{OK: true}
}

func isConnectedUnionFind(n int, edges []UndirectedEdge, index map[NodeID]int) bool {
	parent := make([]int, n)
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		if parent[x] != x {
			parent[x] = find(parent[x])
		}
		return parent[x]
	}
	union := func(a, b int) {
		ra, rb := find(a), find(b)
		if ra != rb {
			parent[rb] = ra
		}
	}
	for _, e := range edges {
		union(index[e.A], index[e.B])
	}
	root := find(0)
	for i := 1; i < n; i++ {
		if find(i) != root {
			return false
		}
	}
	return true
}

// findCycleUndirected returns node indices on a cycle in an undirected graph.
func findCycleUndirected(adj [][]int) []int {
	n := len(adj)
	color := make([]int, n)
	parent := make([]int, n)
	for i := range parent {
		parent[i] = -1
	}
	var cycle []int
	var dfs func(v, p int) bool
	dfs = func(v, p int) bool {
		color[v] = 1
		for _, w := range adj[v] {
			if w == p {
				continue
			}
			if color[w] == 0 {
				parent[w] = v
				if dfs(w, v) {
					return true
				}
			} else if color[w] == 1 {
				cycle = []int{w}
				for cur := v; cur != w && cur >= 0; cur = parent[cur] {
					cycle = append(cycle, cur)
				}
				return true
			}
		}
		color[v] = 2
		return false
	}
	for i := 0; i < n; i++ {
		if color[i] == 0 && dfs(i, -1) {
			return cycle
		}
	}
	return nil
}

// BuildUndirectedEdgesFromLinks maps selected physical links to member adjacency.
func BuildUndirectedEdgesFromLinks(memberSet map[NodeID]struct{}, links []PhysicalLink, selected []PhysicalLinkID) ([]UndirectedEdge, error) {
	idSet := map[PhysicalLinkID]struct{}{}
	for _, id := range selected {
		idSet[id] = struct{}{}
	}
	var edges []UndirectedEdge
	for _, l := range links {
		if !l.State.IsUsableForLogicalNetwork() {
			continue
		}
		if _, ok := idSet[l.ID]; !ok {
			continue
		}
		if _, ok := memberSet[l.InitiatorNodeID]; !ok {
			return nil, codedError{Code: apperror.LinkNotReady, Msg: "link endpoint not in member set"}
		}
		if _, ok := memberSet[l.ListenerNodeID]; !ok {
			return nil, codedError{Code: apperror.LinkNotReady, Msg: "link endpoint not in member set"}
		}
		edges = append(edges, UndirectedEdge{A: l.InitiatorNodeID, B: l.ListenerNodeID})
	}
	return edges, nil
}
