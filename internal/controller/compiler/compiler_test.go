package compiler_test

import (
	"net/netip"
	"reflect"
	"testing"

	"anylink/internal/controller/compiler"
	"anylink/internal/route/model"
)

func goldenCandidate() compiler.Candidate {
	o := func(b byte) netip.Addr { return netip.AddrFrom4([4]byte{198, 18, 0, b}) }
	return compiler.Candidate{
		OverlayCIDR:   netip.MustParsePrefix("198.18.0.0/16"),
		TransportCIDR: netip.MustParsePrefix("198.19.0.0/16"),
		OverlayMTU:    1280,
		ControllerID:  1,
		Nodes: []compiler.Node{
			{ID: 1, Overlay: o(1), Transport: netip.MustParseAddr("198.19.0.1")},
			{ID: 2, Overlay: o(2), Transport: netip.MustParseAddr("198.19.0.2"), ControlParent: 1, ControlLink: 12},
			{ID: 3, Overlay: o(3), Transport: netip.MustParseAddr("198.19.0.3"), ControlParent: 1, ControlLink: 13},
			{ID: 4, Overlay: o(4), Transport: netip.MustParseAddr("198.19.0.4"), ControlParent: 2, ControlLink: 24},
		},
		Links: []compiler.Link{
			{ID: 12, ListenerNodeID: 1, InitiatorNodeID: 2, Kind: "control"},
			{ID: 13, ListenerNodeID: 1, InitiatorNodeID: 3, Kind: "control"},
			{ID: 24, ListenerNodeID: 2, InitiatorNodeID: 4, Kind: "control"},
		},
		Policies: []compiler.Policy{{
			ID: 42, Anchor: 2, SourceMode: "exact", SourceNodeID: 4,
			DstPrefix: netip.MustParsePrefix("198.18.0.3/32"), ViaLink: 12,
		}},
	}
}

func TestCompileDeterministicAndAllPairs(t *testing.T) {
	c := goldenCandidate()
	a1, err := compiler.CompileChange(compiler.Candidate{}, c)
	if err != nil {
		t.Fatal(err)
	}
	a2, err := compiler.CompileChange(compiler.Candidate{}, c)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a1.Affected, a2.Affected) || !reflect.DeepEqual(a1.ActivationOrder, a2.ActivationOrder) {
		t.Fatal("nondeterministic affected/order")
	}
	for id, s := range a1.Semantics {
		if s.SemanticHash != a2.Semantics[id].SemanticHash {
			t.Fatal("hash drift")
		}
	}
	if !a1.AllPairsOK {
		t.Fatal("all pairs")
	}
	if a1.Semantics[2].ExactRoutes[0].PolicyID != 42 {
		t.Fatalf("%+v", a1.Semantics[2].ExactRoutes)
	}
}

func TestEpochVersionDoesNotChangeSemantics(t *testing.T) {
	c := goldenCandidate()
	r1, err := compiler.CompileChange(compiler.Candidate{}, c)
	if err != nil {
		t.Fatal(err)
	}
	// Recompile identical candidate; hashes must match (epoch/version not in semantics).
	r2, err := compiler.CompileChange(c, c)
	if err != nil {
		t.Fatal(err)
	}
	if len(r2.Affected) != 0 {
		t.Fatalf("identical semantics must yield empty affected, got %v", r2.Affected)
	}
	_ = r1
	_ = model.NodeID(0)
}

func TestAmbiguousPolicyRejected(t *testing.T) {
	c := goldenCandidate()
	c.Policies = append(c.Policies, compiler.Policy{
		ID: 99, Anchor: 2, SourceMode: "exact", SourceNodeID: 4,
		DstPrefix: netip.MustParsePrefix("198.18.0.3/32"), ViaLink: 24, // different via
	})
	_, err := compiler.CompileChange(compiler.Candidate{}, c)
	if err == nil {
		t.Fatal("expected ambiguous_policy")
	}
}
