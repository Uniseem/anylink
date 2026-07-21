//go:build !race

package harden_test

import (
	"testing"

	"anylink/internal/harden"
)

func TestCompile200WithinRedLines(t *testing.T) {
	if testing.Short() {
		t.Skip("200-node compile")
	}
	m, err := harden.CompileScale(harden.SupportedMaxNodes, harden.CompileDeadline200)
	if err != nil {
		t.Fatal(err)
	}
	if !m.AllPairsOK {
		t.Fatal("all-pairs")
	}
	if m.MaxSemanticsJSON > harden.MaxSemanticsJSON {
		t.Fatalf("size %d", m.MaxSemanticsJSON)
	}
	if m.OverspecWarning != "" {
		t.Fatal(m.OverspecWarning)
	}
	t.Logf("200-node compile in %s max_semantics_json=%d", m.Duration, m.MaxSemanticsJSON)
}

func TestCompile300OverspecWarnsNoCrash(t *testing.T) {
	if testing.Short() {
		t.Skip("300-node overspec")
	}
	m, err := harden.CompileScale(harden.OverspecNodes, harden.CompileDeadline300)
	if err != nil {
		t.Fatal(err)
	}
	if m.OverspecWarning == "" {
		t.Fatal("expected overspec warning")
	}
	if !m.AllPairsOK {
		t.Fatal("overspec must still complete all-pairs without crash")
	}
	t.Logf("300-node overspec: %s (%s)", m.Duration, m.OverspecWarning)
}
