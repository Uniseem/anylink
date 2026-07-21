package operations_test

import (
	"errors"
	"testing"

	"anylink/internal/controller/operations"
)

func TestSecondaryLinkIdleRefCountZero(t *testing.T) {
	s := operations.NewStore()
	l, err := s.AddSecondaryLink(1, 2, "203.0.113.1", 51820)
	if err != nil {
		t.Fatal(err)
	}
	if l.BusinessRefCount != 0 {
		t.Fatal("new secondary must be unreferenced")
	}
	if err := s.RemoveSecondaryLink(l.ID); err != nil {
		t.Fatal(err)
	}
}

func TestRemoveReferencedLinkConflict(t *testing.T) {
	s := operations.NewStore()
	l, err := s.AddSecondaryLink(1, 2, "203.0.113.1", 51820)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.AddBusinessRef(l.ID)
	err = s.RemoveSecondaryLink(l.ID)
	if !errors.Is(err, operations.ErrLinkReferenced) {
		t.Fatalf("%v", err)
	}
	got, _ := s.Get(l.ID)
	if got == nil || got.BusinessRefCount != 1 {
		t.Fatal("link must remain")
	}
}

func TestEndpointMakeBeforeBreakRollback(t *testing.T) {
	s := operations.NewStore()
	l, err := s.AddSecondaryLink(1, 2, "203.0.113.1", 51820)
	if err != nil {
		t.Fatal(err)
	}
	// Probe new OK, apply, then simulate failure and rollback to old.
	upd, err := s.BeginEndpointUpdate(l.ID, "198.51.100.1", 51821)
	if err != nil || !upd.ProbedOK {
		t.Fatal(err)
	}
	if err := s.ApplyEndpointUpdate(upd); err != nil {
		t.Fatal(err)
	}
	cur, _ := s.Get(l.ID)
	if cur.EndpointHost != "198.51.100.1" {
		t.Fatal(cur.EndpointHost)
	}
	if err := s.RollbackEndpointUpdate(upd); err != nil {
		t.Fatal(err)
	}
	cur, _ = s.Get(l.ID)
	if cur.EndpointHost != "203.0.113.1" || cur.WGEndpointPort != 51820 {
		t.Fatalf("must restore old endpoint: %+v", cur)
	}
}

func TestProbeFailureKeepsOldEndpoint(t *testing.T) {
	s := operations.NewStore()
	l, _ := s.AddSecondaryLink(1, 2, "203.0.113.1", 51820)
	s.Probe = func(host string, port int) error {
		if host == "bad.example" {
			return errors.New("unreachable")
		}
		return nil
	}
	upd, err := s.BeginEndpointUpdate(l.ID, "bad.example", 9)
	if !errors.Is(err, operations.ErrProbeFailed) {
		t.Fatalf("%v", err)
	}
	if upd != nil && upd.ProbedOK {
		t.Fatal("probe must fail")
	}
	cur, _ := s.Get(l.ID)
	if cur.EndpointHost != "203.0.113.1" {
		t.Fatal("old endpoint must remain")
	}
}

func TestNoAutoFailoverOnAdd(t *testing.T) {
	s := operations.NewStore()
	l, _ := s.AddSecondaryLink(1, 2, "203.0.113.1", 51820)
	// Gate: Add must not invent business refs / FIB use.
	if l.BusinessRefCount != 0 || l.Kind != operations.KindSecondary {
		t.Fatal("must stay idle secondary")
	}
}
