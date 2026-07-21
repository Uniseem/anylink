// Package model defines immutable routing types shared by resolver and simulator (T05 / §6).
package model

import "net/netip"

type NodeID uint64
type LinkID uint64
type PolicyID uint64

type DecisionKind uint8

const (
	DecisionLocal DecisionKind = iota
	DecisionForward
	DecisionDrop
)

type DropReason string

const (
	DropNoRoute        DropReason = "no_route"
	DropNonOverlay     DropReason = "non_overlay_address"
	DropInvalidNextHop DropReason = "invalid_next_hop"
)

// RouteDecision is the unique next-hop result (§6.6).
type RouteDecision struct {
	Kind     DecisionKind
	LinkID   LinkID
	PolicyID PolicyID
	Reason   DropReason
	// Match describes which FIB rule fired (empty on drop/local).
	Match string
}

const (
	MatchLocal          = "local"
	MatchExactPolicy    = "exact_policy"
	MatchSubtree        = "subtree"
	MatchDefaultParent  = "default_parent"
)

// ExactRoute is one compiled (src,dst) -> link entry.
type ExactRoute struct {
	Src      netip.Addr
	Dst      netip.Addr
	ViaLink  LinkID
	PolicyID PolicyID
}

// SubtreeRoute is one compiled dst /32 -> child link entry.
type SubtreeRoute struct {
	Dst     netip.Addr
	ViaLink LinkID
}

// ImmutableFIB is the per-node exact table Agent uses at runtime (§6.4).
// After NewImmutableFIB returns, callers must not mutate the maps/slices.
type ImmutableFIB struct {
	SelfOverlay   netip.Addr
	Exact         map[[2]netip.Addr]ExactRoute // key: [src,dst]
	Subtree       map[netip.Addr]SubtreeRoute
	DefaultParent *LinkID // nil => root / no default
	PeerLinks     map[LinkID]struct{}
}

// NewImmutableFIB copies inputs into an immutable FIB.
func NewImmutableFIB(
	self netip.Addr,
	exact []ExactRoute,
	subtree []SubtreeRoute,
	defaultParent *LinkID,
	peerLinks []LinkID,
) *ImmutableFIB {
	f := &ImmutableFIB{
		SelfOverlay: self,
		Exact:       make(map[[2]netip.Addr]ExactRoute, len(exact)),
		Subtree:     make(map[netip.Addr]SubtreeRoute, len(subtree)),
		PeerLinks:   make(map[LinkID]struct{}, len(peerLinks)),
	}
	if defaultParent != nil {
		v := *defaultParent
		f.DefaultParent = &v
	}
	for _, e := range exact {
		f.Exact[[2]netip.Addr{e.Src, e.Dst}] = e
	}
	for _, s := range subtree {
		f.Subtree[s.Dst] = s
	}
	for _, l := range peerLinks {
		f.PeerLinks[l] = struct{}{}
	}
	return f
}

func (f *ImmutableFIB) HasPeer(link LinkID) bool {
	if f == nil {
		return false
	}
	_, ok := f.PeerLinks[link]
	return ok
}

// NodeRuntime is one node's compiled overlay + FIB.
type NodeRuntime struct {
	ID      NodeID
	Overlay netip.Addr
	FIB     *ImmutableFIB
}

// SnapshotRuntime is one full-network compiled view (old or new config).
type SnapshotRuntime struct {
	CIDR      netip.Prefix
	Nodes     map[NodeID]*NodeRuntime
	ByOverlay map[netip.Addr]NodeID
	// Links maps undirected physical link id -> endpoints (order irrelevant).
	Links map[LinkID][2]NodeID
}

// NewSnapshotRuntime indexes nodes by id and overlay.
func NewSnapshotRuntime(cidr netip.Prefix, nodes []*NodeRuntime, links map[LinkID][2]NodeID) *SnapshotRuntime {
	s := &SnapshotRuntime{
		CIDR:      cidr,
		Nodes:     make(map[NodeID]*NodeRuntime, len(nodes)),
		ByOverlay: make(map[netip.Addr]NodeID, len(nodes)),
		Links:     make(map[LinkID][2]NodeID, len(links)),
	}
	for _, n := range nodes {
		if n == nil {
			continue
		}
		cp := *n
		s.Nodes[n.ID] = &cp
		s.ByOverlay[n.Overlay] = n.ID
	}
	for id, ends := range links {
		s.Links[id] = ends
	}
	return s
}

// RemoteNode returns the other endpoint of link as seen from from.
func (s *SnapshotRuntime) RemoteNode(from NodeID, link LinkID) (NodeID, bool) {
	if s == nil {
		return 0, false
	}
	ends, ok := s.Links[link]
	if !ok {
		return 0, false
	}
	switch from {
	case ends[0]:
		return ends[1], true
	case ends[1]:
		return ends[0], true
	default:
		return 0, false
	}
}

func (s *SnapshotRuntime) Node(id NodeID) (*NodeRuntime, bool) {
	if s == nil {
		return nil, false
	}
	n, ok := s.Nodes[id]
	return n, ok
}

func (s *SnapshotRuntime) LookupOverlay(addr netip.Addr) (NodeID, bool) {
	if s == nil {
		return 0, false
	}
	id, ok := s.ByOverlay[addr]
	return id, ok
}

func (s *SnapshotRuntime) NodeCount() int {
	if s == nil {
		return 0
	}
	return len(s.Nodes)
}

func (s *SnapshotRuntime) OverlayCIDR() netip.Prefix {
	if s == nil {
		return netip.Prefix{}
	}
	return s.CIDR
}

// NodeRuntimeChoice selects Old or New FIB for MixedRuntime (§6.8).
type NodeRuntimeChoice uint8

const (
	RuntimeOld NodeRuntimeChoice = iota
	RuntimeNew
)

// MixedRuntimeView selects per-node Old/New config; FIB is never unioned (§6.8).
type MixedRuntimeView struct {
	Old    *SnapshotRuntime
	New    *SnapshotRuntime
	Choice map[NodeID]NodeRuntimeChoice
}

func (m *MixedRuntimeView) OverlayCIDR() netip.Prefix {
	if m != nil && m.New != nil {
		return m.New.OverlayCIDR()
	}
	if m != nil && m.Old != nil {
		return m.Old.OverlayCIDR()
	}
	return netip.Prefix{}
}

func (m *MixedRuntimeView) snapshotFor(id NodeID) *SnapshotRuntime {
	if m == nil {
		return nil
	}
	ch, ok := m.Choice[id]
	if !ok || ch == RuntimeOld {
		return m.Old
	}
	return m.New
}

func (m *MixedRuntimeView) Node(id NodeID) (*NodeRuntime, bool) {
	s := m.snapshotFor(id)
	return s.Node(id)
}

func (m *MixedRuntimeView) LookupOverlay(addr netip.Addr) (NodeID, bool) {
	if m != nil && m.New != nil {
		if id, ok := m.New.LookupOverlay(addr); ok {
			return id, true
		}
	}
	if m != nil && m.Old != nil {
		return m.Old.LookupOverlay(addr)
	}
	return 0, false
}

func (m *MixedRuntimeView) NodeCount() int {
	n, o := 0, 0
	if m != nil && m.New != nil {
		n = m.New.NodeCount()
	}
	if m != nil && m.Old != nil {
		o = m.Old.NodeCount()
	}
	if n > o {
		return n
	}
	return o
}

// RemoteNode uses the Choice node's snapshot link table (§6.8 FIB never unioned;
// link endpoints are shared topology metadata).
func (m *MixedRuntimeView) RemoteNode(from NodeID, link LinkID) (NodeID, bool) {
	s := m.snapshotFor(from)
	if s == nil {
		// Fall back to either snapshot's link table.
		if m != nil && m.New != nil {
			if id, ok := m.New.RemoteNode(from, link); ok {
				return id, true
			}
		}
		if m != nil && m.Old != nil {
			return m.Old.RemoteNode(from, link)
		}
		return 0, false
	}
	return s.RemoteNode(from, link)
}

// RoutingView is the read-only surface ResolveNextHop / SimulateFlow consume.
type RoutingView interface {
	OverlayCIDR() netip.Prefix
	Node(id NodeID) (*NodeRuntime, bool)
	LookupOverlay(addr netip.Addr) (NodeID, bool)
	NodeCount() int
}

// LinkGraph can map a link id to the remote node; required by the simulator.
type LinkGraph interface {
	RemoteNode(from NodeID, link LinkID) (NodeID, bool)
}

var (
	_ RoutingView = (*SnapshotRuntime)(nil)
	_ RoutingView = (*MixedRuntimeView)(nil)
	_ LinkGraph   = (*SnapshotRuntime)(nil)
	_ LinkGraph   = (*MixedRuntimeView)(nil)
)

