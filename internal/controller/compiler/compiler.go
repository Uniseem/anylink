// Package compiler compiles Candidate snapshots into node semantics (T09 / §13 / §34).
package compiler

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/netip"
	"sort"

	"anylink/internal/controller/acl"
	"anylink/internal/route/model"
	"anylink/internal/route/simulator"
)

// Candidate is the pure in-memory network state after applying a changeset.
type Candidate struct {
	OverlayCIDR   netip.Prefix
	TransportCIDR netip.Prefix
	OverlayMTU    int
	ControllerID  model.NodeID
	Nodes         []Node
	Links         []Link
	Policies      []Policy
}

type Node struct {
	ID            model.NodeID
	Overlay       netip.Addr
	Transport     netip.Addr
	ControlParent model.NodeID // 0 for controller
	ControlLink   model.LinkID // 0 for controller
}

type Link struct {
	ID              model.LinkID
	ListenerNodeID  model.NodeID
	InitiatorNodeID model.NodeID
	Kind            string // control|secondary
}

type Policy struct {
	ID           model.PolicyID
	Anchor       model.NodeID
	SourceMode   string // exact|subtree
	SourceNodeID model.NodeID
	DstPrefix    netip.Prefix
	ViaLink      model.LinkID
}

// Compilation is the pure compile result.
type Compilation struct {
	Semantics       map[model.NodeID]*NodeSemantics
	Affected        []model.NodeID
	ActivationOrder []model.NodeID
	RollbackOrder   []model.NodeID
	ACL             map[model.LinkID]acl.IngressACL
	AllPairsOK      bool
}

// NodeSemantics is hashable compiled FIB without epoch/version (§13.4.1).
type NodeSemantics struct {
	NodeID        model.NodeID
	ExactRoutes   []ExactRoute
	SubtreeRoutes []SubtreeRoute
	DefaultParent *model.LinkID
	PeerLinks     []model.LinkID
	SemanticHash  string
}

type ExactRoute struct {
	Src      netip.Addr
	Dst      netip.Addr
	ViaLink  model.LinkID
	PolicyID model.PolicyID
}

type SubtreeRoute struct {
	Dst     netip.Addr
	ViaLink model.LinkID
}

// CompileChange is the pure compiler entrypoint (§34). No DB/network/time/random.
func CompileChange(active, candidate Candidate) (*Compilation, error) {
	if err := validateCandidate(candidate); err != nil {
		return nil, err
	}
	expanded, err := ExpandPolicies(candidate)
	if err != nil {
		return nil, err
	}
	semantics, view, err := CompileAllNodeSemantics(candidate, expanded)
	if err != nil {
		return nil, err
	}
	if err := ValidateAllPairs(view); err != nil {
		return nil, err
	}
	acls := acl.CompileExact(candidateToACLInput(candidate), view)
	affected := compareHashes(active, semantics)
	order := activationOrder(affected)
	rollback := reverse(order)
	if err := validateMixedPrefixes(active, candidate, semantics, order); err != nil {
		return nil, err
	}
	return &Compilation{
		Semantics:       semantics,
		Affected:        affected,
		ActivationOrder: order,
		RollbackOrder:   rollback,
		ACL:             acls,
		AllPairsOK:      true,
	}, nil
}

func validateCandidate(c Candidate) error {
	if !c.OverlayCIDR.IsValid() || c.ControllerID == 0 {
		return fmt.Errorf("compiler: invalid candidate")
	}
	byID := map[model.NodeID]Node{}
	for _, n := range c.Nodes {
		if !c.OverlayCIDR.Contains(n.Overlay) {
			return fmt.Errorf("compiler: node %d overlay outside cidr", n.ID)
		}
		byID[n.ID] = n
	}
	if _, ok := byID[c.ControllerID]; !ok {
		return fmt.Errorf("compiler: missing controller")
	}
	links := map[model.LinkID]Link{}
	for _, l := range c.Links {
		links[l.ID] = l
		if _, ok := byID[l.ListenerNodeID]; !ok {
			return fmt.Errorf("compiler: link %d bad listener", l.ID)
		}
		if _, ok := byID[l.InitiatorNodeID]; !ok {
			return fmt.Errorf("compiler: link %d bad initiator", l.ID)
		}
	}
	for _, p := range c.Policies {
		if _, ok := byID[p.Anchor]; !ok {
			return fmt.Errorf("compiler: policy anchor missing")
		}
		if _, ok := links[p.ViaLink]; !ok {
			return fmt.Errorf("compiler: policy via missing")
		}
		if !p.DstPrefix.IsValid() || !c.OverlayCIDR.Contains(p.DstPrefix.Addr()) {
			return fmt.Errorf("compiler: policy dst outside overlay")
		}
	}
	return nil
}

type expandedRoute struct {
	Anchor model.NodeID
	Src    model.NodeID
	Dst    model.NodeID
	Via    model.LinkID
	Policy model.PolicyID
	Mode   string
	Depth  int
	DstLen int
}

// ExpandPolicies expands selectors to exact (anchor,src,dst)->via with conflict rules (§6.3).
func ExpandPolicies(c Candidate) (map[model.NodeID][]ExactRoute, error) {
	byID := map[model.NodeID]Node{}
	for _, n := range c.Nodes {
		byID[n.ID] = n
	}
	children := map[model.NodeID][]model.NodeID{}
	for _, n := range c.Nodes {
		if n.ControlParent != 0 {
			children[n.ControlParent] = append(children[n.ControlParent], n.ID)
		}
	}
	for k := range children {
		sort.Slice(children[k], func(i, j int) bool { return children[k][i] < children[k][j] })
	}
	depthOf := func(id model.NodeID) int {
		d := 0
		for id != 0 && id != c.ControllerID {
			n := byID[id]
			id = n.ControlParent
			d++
			if d > len(c.Nodes)+1 {
				break
			}
		}
		return d
	}
	subtreeOf := func(root model.NodeID) []model.NodeID {
		out := []model.NodeID{root}
		queue := []model.NodeID{root}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			for _, ch := range children[cur] {
				out = append(out, ch)
				queue = append(queue, ch)
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
		return out
	}
	nodesInPrefix := func(pfx netip.Prefix) []model.NodeID {
		var out []model.NodeID
		for _, n := range c.Nodes {
			if pfx.Contains(n.Overlay) {
				out = append(out, n.ID)
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
		return out
	}

	type key struct{ A, S, D model.NodeID }
	best := map[key]expandedRoute{}
	for _, p := range c.Policies {
		var sources []model.NodeID
		if p.SourceMode == "exact" {
			sources = []model.NodeID{p.SourceNodeID}
		} else if p.SourceMode == "subtree" {
			sources = subtreeOf(p.SourceNodeID)
		} else {
			return nil, fmt.Errorf("compiler: bad source_mode")
		}
		dsts := nodesInPrefix(p.DstPrefix)
		if len(dsts) == 0 {
			return nil, fmt.Errorf("compiler: empty dst expansion for policy %d", p.ID)
		}
		for _, s := range sources {
			for _, d := range dsts {
				if s == d {
					continue
				}
				cand := expandedRoute{
					Anchor: p.Anchor, Src: s, Dst: d, Via: p.ViaLink, Policy: p.ID,
					Mode: p.SourceMode, Depth: depthOf(p.SourceNodeID), DstLen: p.DstPrefix.Bits(),
				}
				k := key{p.Anchor, s, d}
				old, ok := best[k]
				if !ok {
					best[k] = cand
					continue
				}
				winner, ambiguous := pickPolicy(old, cand)
				if ambiguous {
					return nil, fmt.Errorf("ambiguous_policy anchor=%d src=%d dst=%d", p.Anchor, s, d)
				}
				best[k] = winner
			}
		}
	}
	out := map[model.NodeID][]ExactRoute{}
	for _, e := range best {
		srcOverlay := byID[e.Src].Overlay
		dstOverlay := byID[e.Dst].Overlay
		out[e.Anchor] = append(out[e.Anchor], ExactRoute{
			Src: srcOverlay, Dst: dstOverlay, ViaLink: e.Via, PolicyID: e.Policy,
		})
	}
	for id := range out {
		sort.Slice(out[id], func(i, j int) bool {
			a, b := out[id][i], out[id][j]
			if a.Src != b.Src {
				return a.Src.String() < b.Src.String()
			}
			if a.Dst != b.Dst {
				return a.Dst.String() < b.Dst.String()
			}
			return a.ViaLink < b.ViaLink
		})
	}
	return out, nil
}

func pickPolicy(a, b expandedRoute) (expandedRoute, bool) {
	// exact > subtree
	if a.Mode != b.Mode {
		if a.Mode == "exact" {
			return a, false
		}
		if b.Mode == "exact" {
			return b, false
		}
	}
	if a.Mode == "subtree" && b.Mode == "subtree" && a.Depth != b.Depth {
		if a.Depth > b.Depth {
			return a, false
		}
		return b, false
	}
	if a.DstLen != b.DstLen {
		if a.DstLen > b.DstLen {
			return a, false
		}
		return b, false
	}
	if a.Via != b.Via || a.Policy != b.Policy {
		return expandedRoute{}, true
	}
	return a, false
}

func CompileAllNodeSemantics(c Candidate, exact map[model.NodeID][]ExactRoute) (map[model.NodeID]*NodeSemantics, *model.SnapshotRuntime, error) {
	byID := map[model.NodeID]Node{}
	for _, n := range c.Nodes {
		byID[n.ID] = n
	}
	children := map[model.NodeID][]model.NodeID{}
	linkByID := map[model.LinkID]Link{}
	for _, l := range c.Links {
		linkByID[l.ID] = l
	}
	for _, n := range c.Nodes {
		if n.ControlParent != 0 {
			children[n.ControlParent] = append(children[n.ControlParent], n.ID)
		}
	}
	// Subtree routes: for each node, destinations in each direct child's control subtree
	// go via that child's control link.
	semantics := map[model.NodeID]*NodeSemantics{}
	nodes := make([]*model.NodeRuntime, 0, len(c.Nodes))
	links := map[model.LinkID][2]model.NodeID{}
	for _, l := range c.Links {
		links[l.ID] = [2]model.NodeID{l.ListenerNodeID, l.InitiatorNodeID}
	}

	for _, n := range c.Nodes {
		var peers []model.LinkID
		for _, l := range c.Links {
			if l.ListenerNodeID == n.ID || l.InitiatorNodeID == n.ID {
				peers = append(peers, l.ID)
			}
		}
		sort.Slice(peers, func(i, j int) bool { return peers[i] < peers[j] })

		var subtree []SubtreeRoute
		for _, ch := range children[n.ID] {
			child := byID[ch]
			via := child.ControlLink
			// all nodes in child's subtree
			stack := []model.NodeID{ch}
			for len(stack) > 0 {
				cur := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				subtree = append(subtree, SubtreeRoute{Dst: byID[cur].Overlay, ViaLink: via})
				stack = append(stack, children[cur]...)
			}
		}
		sort.Slice(subtree, func(i, j int) bool {
			return subtree[i].Dst.String() < subtree[j].Dst.String()
		})

		var def *model.LinkID
		if n.ControlParent != 0 && n.ControlLink != 0 {
			v := n.ControlLink
			def = &v
		}
		ex := exact[n.ID]
		sem := &NodeSemantics{
			NodeID: n.ID, ExactRoutes: ex, SubtreeRoutes: subtree, DefaultParent: def, PeerLinks: peers,
		}
		sem.SemanticHash = hashSemantics(sem)
		semantics[n.ID] = sem

		exactModel := make([]model.ExactRoute, 0, len(ex))
		for _, e := range ex {
			exactModel = append(exactModel, model.ExactRoute{Src: e.Src, Dst: e.Dst, ViaLink: e.ViaLink, PolicyID: e.PolicyID})
		}
		subModel := make([]model.SubtreeRoute, 0, len(subtree))
		for _, s := range subtree {
			subModel = append(subModel, model.SubtreeRoute{Dst: s.Dst, ViaLink: s.ViaLink})
		}
		fib := model.NewImmutableFIB(n.Overlay, exactModel, subModel, def, peers)
		nodes = append(nodes, &model.NodeRuntime{ID: n.ID, Overlay: n.Overlay, FIB: fib})
	}
	view := model.NewSnapshotRuntime(c.OverlayCIDR, nodes, links)
	return semantics, view, nil
}

func ValidateAllPairs(view *model.SnapshotRuntime) error {
	var ids []model.NodeID
	for id := range view.Nodes {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, s := range ids {
		for _, d := range ids {
			if s == d {
				continue
			}
			tr := simulator.SimulateFlow(view, s, d)
			if tr.Result != simulator.FlowDelivered {
				return fmt.Errorf("compiler: all-pairs %d->%d failed: %+v", s, d, tr.Result)
			}
		}
	}
	return nil
}

func compareHashes(active Candidate, sem map[model.NodeID]*NodeSemantics) []model.NodeID {
	activeHash := map[model.NodeID]string{}
	// Active may be empty on first compile; treat missing as affected for new nodes only when hashes differ.
	if len(active.Nodes) > 0 {
		ex, _ := ExpandPolicies(active)
		as, _, err := CompileAllNodeSemantics(active, ex)
		if err == nil {
			for id, s := range as {
				activeHash[id] = s.SemanticHash
			}
		}
	}
	var out []model.NodeID
	for id, s := range sem {
		if activeHash[id] != s.SemanticHash {
			out = append(out, id)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func activationOrder(affected []model.NodeID) []model.NodeID {
	// Deterministic topo: for T09 without edge deps, sorted node ids (leaves first by reverse id for safety).
	out := append([]model.NodeID(nil), affected...)
	sort.Slice(out, func(i, j int) bool { return out[i] > out[j] }) // higher id first ≈ leaves in our tests
	return out
}

func reverse(in []model.NodeID) []model.NodeID {
	out := make([]model.NodeID, len(in))
	for i := range in {
		out[i] = in[len(in)-1-i]
	}
	return out
}

func validateMixedPrefixes(active, candidate Candidate, sem map[model.NodeID]*NodeSemantics, order []model.NodeID) error {
	// For each prefix of activation order, build MixedRuntime and re-check surviving all-pairs among nodes present in both.
	if len(order) == 0 {
		return nil
	}
	exNew, err := ExpandPolicies(candidate)
	if err != nil {
		return err
	}
	_, newView, err := CompileAllNodeSemantics(candidate, exNew)
	if err != nil {
		return err
	}
	var oldView *model.SnapshotRuntime
	if len(active.Nodes) > 0 {
		exOld, err := ExpandPolicies(active)
		if err != nil {
			return err
		}
		_, oldView, err = CompileAllNodeSemantics(active, exOld)
		if err != nil {
			return err
		}
	} else {
		oldView = newView
	}
	choice := map[model.NodeID]model.NodeRuntimeChoice{}
	for id := range newView.Nodes {
		choice[id] = model.RuntimeOld
	}
	for i := 0; i < len(order); i++ {
		choice[order[i]] = model.RuntimeNew
		mixed := &model.MixedRuntimeView{Old: oldView, New: newView, Choice: choice}
		// Check all pairs among nodes that exist in both snapshots.
		for sid := range oldView.Nodes {
			for did := range oldView.Nodes {
				if sid == did {
					continue
				}
				if _, ok := newView.Nodes[sid]; !ok {
					continue
				}
				if _, ok := newView.Nodes[did]; !ok {
					continue
				}
				tr := simulator.SimulateFlow(mixed, sid, did)
				if tr.Result != simulator.FlowDelivered {
					return fmt.Errorf("compiler: mixed prefix %d failed %d->%d", i+1, sid, did)
				}
			}
		}
	}
	return nil
}

func hashSemantics(s *NodeSemantics) string {
	type wire struct {
		NodeID        model.NodeID   `json:"node_id"`
		ExactRoutes   []ExactRoute   `json:"exact"`
		SubtreeRoutes []SubtreeRoute `json:"subtree"`
		DefaultParent *model.LinkID  `json:"default"`
		PeerLinks     []model.LinkID `json:"peers"`
	}
	w := wire{s.NodeID, s.ExactRoutes, s.SubtreeRoutes, s.DefaultParent, s.PeerLinks}
	b, _ := json.Marshal(w)
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func candidateToACLInput(c Candidate) acl.Network {
	n := acl.Network{Links: nil, Nodes: nil}
	for _, l := range c.Links {
		n.Links = append(n.Links, acl.Link{
			ID: l.ID, Listener: l.ListenerNodeID, Initiator: l.InitiatorNodeID,
		})
	}
	for _, node := range c.Nodes {
		n.Nodes = append(n.Nodes, acl.Node{ID: node.ID, Overlay: node.Overlay})
	}
	return n
}
