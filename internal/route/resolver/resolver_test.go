package resolver_test

import (
	"net/netip"
	"testing"

	"anylink/internal/route/model"
	"anylink/internal/route/resolver"
)

func TestLookupOrder(t *testing.T) {
	cidr := netip.MustParsePrefix("198.18.0.0/16")
	self := netip.MustParseAddr("198.18.0.2")
	src := netip.MustParseAddr("198.18.0.4")
	dst := netip.MustParseAddr("198.18.0.3")
	parent := model.LinkID(12)
	fib := model.NewImmutableFIB(
		self,
		[]model.ExactRoute{{
			Src: src, Dst: dst, ViaLink: 99, PolicyID: 7,
		}},
		[]model.SubtreeRoute{{Dst: dst, ViaLink: 24}},
		&parent,
		[]model.LinkID{12, 24, 99},
	)
	view := model.NewSnapshotRuntime(cidr, []*model.NodeRuntime{{
		ID: 2, Overlay: self, FIB: fib,
	}}, map[model.LinkID][2]model.NodeID{
		12: {1, 2}, 24: {2, 4}, 99: {2, 3},
	})

	// Local
	d := resolver.ResolveNextHop(view, 2, src, self)
	if d.Kind != model.DecisionLocal || d.Match != model.MatchLocal {
		t.Fatalf("%+v", d)
	}
	// Exact wins over subtree/default
	d = resolver.ResolveNextHop(view, 2, src, dst)
	if d.Kind != model.DecisionForward || d.Match != model.MatchExactPolicy || d.LinkID != 99 || d.PolicyID != 7 {
		t.Fatalf("%+v", d)
	}
	// Subtree when no exact
	otherSrc := netip.MustParseAddr("198.18.0.1")
	d = resolver.ResolveNextHop(view, 2, otherSrc, dst)
	if d.Kind != model.DecisionForward || d.Match != model.MatchSubtree || d.LinkID != 24 {
		t.Fatalf("%+v", d)
	}
	// Default parent
	unalloc := netip.MustParseAddr("198.18.0.99")
	d = resolver.ResolveNextHop(view, 2, src, unalloc)
	if d.Kind != model.DecisionForward || d.Match != model.MatchDefaultParent || d.LinkID != 12 {
		t.Fatalf("%+v", d)
	}
}

func TestDrops(t *testing.T) {
	cidr := netip.MustParsePrefix("198.18.0.0/16")
	self := netip.MustParseAddr("198.18.0.1")
	fib := model.NewImmutableFIB(self, nil, nil, nil, nil) // root, no default
	view := model.NewSnapshotRuntime(cidr, []*model.NodeRuntime{{
		ID: 1, Overlay: self, FIB: fib,
	}}, nil)

	src := netip.MustParseAddr("198.18.0.1")
	d := resolver.ResolveNextHop(view, 1, src, netip.MustParseAddr("198.18.0.50"))
	if d.Kind != model.DecisionDrop || d.Reason != model.DropNoRoute {
		t.Fatalf("%+v", d)
	}
	d = resolver.ResolveNextHop(view, 1, src, netip.MustParseAddr("10.0.0.1"))
	if d.Reason != model.DropNonOverlay {
		t.Fatalf("%+v", d)
	}

	bad := model.LinkID(5)
	fib2 := model.NewImmutableFIB(self, nil, []model.SubtreeRoute{{
		Dst: netip.MustParseAddr("198.18.0.2"), ViaLink: bad,
	}}, nil, nil) // peer missing
	view2 := model.NewSnapshotRuntime(cidr, []*model.NodeRuntime{{
		ID: 1, Overlay: self, FIB: fib2,
	}}, nil)
	d = resolver.ResolveNextHop(view2, 1, src, netip.MustParseAddr("198.18.0.2"))
	if d.Reason != model.DropInvalidNextHop {
		t.Fatalf("%+v", d)
	}
}

func FuzzResolveNextHop(f *testing.F) {
	f.Add(uint64(1), uint64(2), uint64(3), []byte{198, 18, 0, 1}, []byte{198, 18, 0, 2}, []byte{198, 18, 0, 3})
	f.Fuzz(func(t *testing.T, cur, a, b uint64, sb, db, xb []byte) {
		if len(sb) < 4 || len(db) < 4 || len(xb) < 4 {
			return
		}
		cidr := netip.MustParsePrefix("198.18.0.0/16")
		overlay := func(p []byte) netip.Addr {
			return netip.AddrFrom4([4]byte{p[0], p[1], p[2], p[3]})
		}
		self := overlay(sb)
		dst := overlay(db)
		src := overlay(xb)
		link := model.LinkID(a%16 + 1)
		parent := model.LinkID(b%16 + 1)
		peers := []model.LinkID{link, parent}
		fib := model.NewImmutableFIB(self,
			[]model.ExactRoute{{Src: src, Dst: dst, ViaLink: link, PolicyID: 1}},
			[]model.SubtreeRoute{{Dst: dst, ViaLink: link}},
			&parent,
			peers,
		)
		view := model.NewSnapshotRuntime(cidr, []*model.NodeRuntime{{
			ID: model.NodeID(cur%8 + 1), Overlay: self, FIB: fib,
		}}, map[model.LinkID][2]model.NodeID{
			link:   {1, 2},
			parent: {1, 3},
		})
		d1 := resolver.ResolveNextHop(view, model.NodeID(cur%8+1), src, dst)
		d2 := resolver.ResolveNextHop(view, model.NodeID(cur%8+1), src, dst)
		if d1 != d2 {
			t.Fatalf("nondeterministic: %+v vs %+v", d1, d2)
		}
	})
}
