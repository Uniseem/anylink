package delete_test

import (
	"errors"
	"testing"

	"anylink/internal/delete"
)

func TestRejectControlChildren(t *testing.T) {
	s := delete.NewStore()
	s.PutNode(delete.Node{ID: 2, ParentID: 1, ControlChildren: []uint64{9}})
	_, err := s.StartOnline("op1", 2, false, false)
	if !errors.Is(err, delete.ErrHasControlChildren) {
		t.Fatal(err)
	}
}

func TestTransitKeepsForwardingUntilDetachCommit(t *testing.T) {
	s := delete.NewStore()
	s.PutNode(delete.Node{ID: 1, IsControl: true})
	s.PutNode(delete.Node{ID: 2, ParentID: 1}) // transit
	s.PutNode(delete.Node{ID: 3, ParentID: 2})
	op, err := s.StartOnline("op-del", 2, false, false)
	if err != nil {
		t.Fatal(err)
	}
	n, _ := s.GetNode(2)
	if !n.Forwarding || n.State != delete.StateRemoving {
		t.Fatalf("%+v", n)
	}
	if err := s.AssertTransitKeepsForwardingUntilDetach(op.ID); err != nil {
		t.Fatal(err)
	}
	// Must not drop parent capability before EXECUTE ACK.
	if err := s.DropParentCapability(op.ID); !errors.Is(err, delete.ErrCapabilityTooEarly) {
		t.Fatal(err)
	}
	if err := s.DetachCommitDecided(op.ID); err != nil {
		t.Fatal(err)
	}
	n, _ = s.GetNode(2)
	if n.Forwarding {
		t.Fatal("after commit_decided survivors no longer need target forwarding")
	}
	if err := s.Execute(op.ID, true); err != nil {
		t.Fatal(err)
	}
	got, ok := s.GetOp(op.ID)
	if !ok || !got.ExecuteACKed || got.Outcome != delete.OutcomeOK {
		t.Fatalf("%+v", got)
	}
	if err := s.FinalizeParentAfterACK(op.ID); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetOp(op.ID)
	if got.ParentCapabilityHeld {
		t.Fatal("capability must drop only after final ACK")
	}
}

func TestExecuteBeforeDetachRejected(t *testing.T) {
	s := delete.NewStore()
	s.PutNode(delete.Node{ID: 2, ParentID: 1})
	op, _ := s.StartOnline("op2", 2, false, false)
	if err := s.Execute(op.ID, true); !errors.Is(err, delete.ErrDetachNotCommitted) {
		t.Fatal(err)
	}
}

func TestOfflineDeleteUnknownCleanup(t *testing.T) {
	s := delete.NewStore()
	s.PutNode(delete.Node{ID: 5, ParentID: 1})
	op, err := s.OfflineDelete("op-off", 5, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if op.Outcome != delete.OutcomeUnknownLocalCleanup || op.LocalCleanupKnown {
		t.Fatalf("%+v", op)
	}
	n, _ := s.GetNode(5)
	if n.State != delete.StateDeleted {
		t.Fatal(n.State)
	}
}

func TestCannotDeleteControl(t *testing.T) {
	s := delete.NewStore()
	s.PutNode(delete.Node{ID: 1, IsControl: true})
	_, err := s.StartOnline("op", 1, false, false)
	if !errors.Is(err, delete.ErrIsControl) {
		t.Fatal(err)
	}
}
