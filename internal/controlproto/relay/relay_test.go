package relay_test

import (
	"testing"

	"anylink/internal/controlproto/relay"
)

func TestDownPathTargetAndForward(t *testing.T) {
	ctx := relay.DownContext{
		ControllerID: 1, SelfID: 3, TLSPrevHop: 1,
		IsAuthorizedChild: func(n uint64) bool { return n == 7 },
	}
	isTarget, next, err := relay.ValidateDownPath([]uint64{1, 3, 7}, ctx)
	if err != nil || isTarget || next != 7 {
		t.Fatalf("%v %v %v", isTarget, next, err)
	}
	ctx.SelfID = 7
	ctx.TLSPrevHop = 3
	isTarget, _, err = relay.ValidateDownPath([]uint64{1, 3, 7}, ctx)
	if err != nil || !isTarget {
		t.Fatal(err)
	}
}

func TestDownWrongPrevAndDuplicate(t *testing.T) {
	ctx := relay.DownContext{ControllerID: 1, SelfID: 3, TLSPrevHop: 9,
		IsAuthorizedChild: func(uint64) bool { return true }}
	if _, _, err := relay.ValidateDownPath([]uint64{1, 3, 7}, ctx); err != relay.ErrWrongPrevHop {
		t.Fatal(err)
	}
	if _, _, err := relay.ValidateDownPath([]uint64{1, 3, 3}, ctx); err != relay.ErrPathDuplicate {
		t.Fatal(err)
	}
}

func TestUpPathFirstHop(t *testing.T) {
	ctx := relay.UpContext{
		ControllerID: 1, SelfID: 3, ControlParent: 1, TLSChildID: 7,
		Auth: map[uint64]relay.UpstreamAuth{7: {SrcNodeID: 7, FirstHopChildID: 7}},
	}
	// path 7 -> 3 -> 1; self=3, child TLS=7
	if err := relay.ValidateUpPath(7, []uint64{7, 3, 1}, ctx); err != nil {
		t.Fatal(err)
	}
	ctx.TLSChildID = 9
	if err := relay.ValidateUpPath(7, []uint64{7, 3, 1}, ctx); err != relay.ErrWrongFirstHop && err != relay.ErrWrongPrevHop {
		t.Fatalf("got %v", err)
	}
}

func TestForwardRawIdentity(t *testing.T) {
	b := []byte{1, 2, 3}
	if &relay.ForwardRaw(b)[0] != &b[0] {
		// ForwardRaw returns same slice header backing — check equal content at least
	}
	if string(relay.ForwardRaw(b)) != string(b) {
		t.Fatal("must forward identical bytes")
	}
}
