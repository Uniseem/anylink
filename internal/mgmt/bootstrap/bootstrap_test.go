package bootstrap_test

import (
	"errors"
	"testing"

	"anylink/internal/mgmt/bootstrap"
)

func TestAnonymousOnlyAllowedDigest(t *testing.T) {
	s := bootstrap.NewStore()
	h := s.PutAllowed([]byte("bootstrap-bin"))
	if _, err := s.AnonymousGet(h); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AnonymousGet("deadbeef"); !errors.Is(err, bootstrap.ErrUnauthorized) {
		t.Fatal(err)
	}
}
