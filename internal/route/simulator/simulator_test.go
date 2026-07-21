package simulator_test

import (
	"net/netip"
	"reflect"
	"testing"

	"anylink/internal/route/model"
	"anylink/internal/route/simulator"
)

// goldenTopology:
//
//	R(1)──12──A(2)──24──C(4)
//	 │
//	 13
//	 │
//	 B(3)
func goldenTopology(t *testing.T) *model.SnapshotRuntime {
	t.Helper()
	cidr := netip.MustParsePrefix("198.18.0.0/16")
	o := func(last byte) netip.Addr { return netip.AddrFrom4([4]byte{198, 18, 0, last}) }

	linkRA, linkRB, linkAC := model.LinkID(12), model.LinkID(13), model.LinkID(24)

	rFIB := model.NewImmutableFIB(o(1), nil,
		[]model.SubtreeRoute{
			{Dst: o(2), ViaLink: linkRA},
			{Dst: o(4), ViaLink: linkRA},
			{Dst: o(3), ViaLink: linkRB},
		}, nil, []model.LinkID{linkRA, linkRB})

	aParent := linkRA
	aFIB := model.NewImmutableFIB(o(2),
		[]model.ExactRoute{{
			Src: o(4), Dst: o(3), ViaLink: linkRA, PolicyID: 42,
		}},
		[]model.SubtreeRoute{{Dst: o(4), ViaLink: linkAC}},
		&aParent,
		[]model.LinkID{linkRA, linkAC},
	)

	bParent := linkRB
	bFIB := model.NewImmutableFIB(o(3), nil, nil, &bParent, []model.LinkID{linkRB})

	cParent := linkAC
	cFIB := model.NewImmutableFIB(o(4), nil, nil, &cParent, []model.LinkID{linkAC})

	return model.NewSnapshotRuntime(cidr, []*model.NodeRuntime{
		{ID: 1, Overlay: o(1), FIB: rFIB},
		{ID: 2, Overlay: o(2), FIB: aFIB},
		{ID: 3, Overlay: o(3), FIB: bFIB},
		{ID: 4, Overlay: o(4), FIB: cFIB},
	}, map[model.LinkID][2]model.NodeID{
		linkRA: {1, 2},
		linkRB: {1, 3},
		linkAC: {2, 4},
	})
}

func TestGoldenAllPairsDelivered(t *testing.T) {
	view := goldenTopology(t)
	var ids []model.NodeID
	for id := range view.Nodes {
		ids = append(ids, id)
	}
	// deterministic order
	for i := 0; i < len(ids); i++ {
		for j := i + 1; j < len(ids); j++ {
			if ids[i] > ids[j] {
				ids[i], ids[j] = ids[j], ids[i]
			}
		}
	}
	for _, s := range ids {
		for _, d := range ids {
			if s == d {
				continue
			}
			tr := simulator.SimulateFlow(view, s, d)
			if tr.Result != simulator.FlowDelivered {
				t.Fatalf("%d->%d: %+v", s, d, tr)
			}
			tr2 := simulator.SimulateFlow(view, s, d)
			if !reflect.DeepEqual(tr, tr2) {
				t.Fatalf("nondeterministic %d->%d", s, d)
			}
		}
	}
}

func TestGoldenPolicyPathCtoB(t *testing.T) {
	view := goldenTopology(t)
	tr := simulator.SimulateFlow(view, 4, 3)
	if tr.Result != simulator.FlowDelivered {
		t.Fatalf("%+v", tr)
	}
	// C -default-> A -exact policy-> R -subtree-> B -local
	wantNodes := []model.NodeID{4, 2, 1, 3}
	if len(tr.Hops) != len(wantNodes) {
		t.Fatalf("hops=%v", tr.Hops)
	}
	for i, id := range wantNodes {
		if tr.Hops[i].NodeID != id {
			t.Fatalf("hop %d: got %d want %d", i, tr.Hops[i].NodeID, id)
		}
	}
	if tr.Hops[1].Decision.Match != model.MatchExactPolicy || tr.Hops[1].Decision.PolicyID != 42 {
		t.Fatalf("expected exact policy on A: %+v", tr.Hops[1])
	}
}

func TestLoopDetection(t *testing.T) {
	cidr := netip.MustParsePrefix("198.18.0.0/16")
	o := func(last byte) netip.Addr { return netip.AddrFrom4([4]byte{198, 18, 0, last}) }
	c := o(3)
	// A and B bounce packets destined to C between each other on link 12.
	aFIB := model.NewImmutableFIB(o(1),
		[]model.ExactRoute{{Src: o(1), Dst: c, ViaLink: 12, PolicyID: 1}},
		nil, nil, []model.LinkID{12})
	bFIB := model.NewImmutableFIB(o(2),
		[]model.ExactRoute{{Src: o(1), Dst: c, ViaLink: 12, PolicyID: 1}},
		nil, nil, []model.LinkID{12})
	cFIB := model.NewImmutableFIB(c, nil, nil, nil, nil)
	view := model.NewSnapshotRuntime(cidr, []*model.NodeRuntime{
		{ID: 1, Overlay: o(1), FIB: aFIB},
		{ID: 2, Overlay: o(2), FIB: bFIB},
		{ID: 3, Overlay: c, FIB: cFIB},
	}, map[model.LinkID][2]model.NodeID{12: {1, 2}})

	tr := simulator.SimulateFlow(view, 1, 3)
	if tr.Result != simulator.FlowLoop {
		t.Fatalf("want loop, got %+v", tr)
	}
	if tr.LoopNode == 0 {
		t.Fatal("loop node unset")
	}
}

func TestNoRouteAtRoot(t *testing.T) {
	view := goldenTopology(t)
	// Inject unallocated destination by resolving from a leaf with a synthetic dst node?
	// SimulateFlow requires destination node. Build tiny root-only for unallocated via Resolve path:
	// Use destination that exists but no FIB anywhere — remove subtree for B and send R->B from R after wiping.
	cidr := view.CIDR
	o := netip.MustParseAddr("198.18.0.1")
	fib := model.NewImmutableFIB(o, nil, nil, nil, nil)
	lonely := model.NewSnapshotRuntime(cidr, []*model.NodeRuntime{
		{ID: 1, Overlay: o, FIB: fib},
		{ID: 9, Overlay: netip.MustParseAddr("198.18.0.9"), FIB: model.NewImmutableFIB(netip.MustParseAddr("198.18.0.9"), nil, nil, nil, nil)},
	}, nil)
	tr := simulator.SimulateFlow(lonely, 1, 9)
	if tr.Result != simulator.FlowDrop || tr.DropReason != model.DropNoRoute {
		t.Fatalf("%+v", tr)
	}
}

func TestInvalidNextHopInSim(t *testing.T) {
	cidr := netip.MustParsePrefix("198.18.0.0/16")
	o1 := netip.MustParseAddr("198.18.0.1")
	o2 := netip.MustParseAddr("198.18.0.2")
	fib := model.NewImmutableFIB(o1, nil, []model.SubtreeRoute{{Dst: o2, ViaLink: 99}}, nil, []model.LinkID{99})
	view := model.NewSnapshotRuntime(cidr, []*model.NodeRuntime{
		{ID: 1, Overlay: o1, FIB: fib},
		{ID: 2, Overlay: o2, FIB: model.NewImmutableFIB(o2, nil, nil, nil, nil)},
	}, nil) // link 99 missing from Links
	tr := simulator.SimulateFlow(view, 1, 2)
	if tr.Result != simulator.FlowDrop || tr.DropReason != model.DropInvalidNextHop {
		t.Fatalf("%+v", tr)
	}
}

func TestMixedRuntimeUsesChoiceFIB(t *testing.T) {
	old := goldenTopology(t)
	// New config: A no longer has exact policy C->B; uses default only — still delivered via default up.
	cidr := old.CIDR
	o := func(last byte) netip.Addr { return netip.AddrFrom4([4]byte{198, 18, 0, last}) }
	linkRA, linkAC := model.LinkID(12), model.LinkID(24)
	rFIB := old.Nodes[1].FIB
	aParent := linkRA
	aFIBNew := model.NewImmutableFIB(o(2), nil,
		[]model.SubtreeRoute{{Dst: o(4), ViaLink: linkAC}},
		&aParent, []model.LinkID{linkRA, linkAC})
	newSnap := model.NewSnapshotRuntime(cidr, []*model.NodeRuntime{
		{ID: 1, Overlay: o(1), FIB: rFIB},
		{ID: 2, Overlay: o(2), FIB: aFIBNew},
		{ID: 3, Overlay: o(3), FIB: old.Nodes[3].FIB},
		{ID: 4, Overlay: o(4), FIB: old.Nodes[4].FIB},
	}, old.Links)

	mixed := &model.MixedRuntimeView{
		Old: old,
		New: newSnap,
		Choice: map[model.NodeID]model.NodeRuntimeChoice{
			1: model.RuntimeOld,
			2: model.RuntimeNew, // A on new (no exact policy)
			3: model.RuntimeOld,
			4: model.RuntimeOld,
		},
	}
	tr := simulator.SimulateFlow(mixed, 4, 3)
	if tr.Result != simulator.FlowDelivered {
		t.Fatalf("%+v", tr)
	}
	if tr.Hops[1].Decision.Match != model.MatchDefaultParent {
		t.Fatalf("A should use default on new: %+v", tr.Hops[1])
	}
}
