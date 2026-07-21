package harden_test

import (
	"testing"
	"time"

	"anylink/internal/harden"
)

func TestAppendixCChecklistPresent(t *testing.T) {
	items := harden.AppendixCChecklist()
	if len(items) < 8 {
		t.Fatal(len(items))
	}
	var uncovered int
	for _, it := range items {
		if !it.Covered {
			uncovered++
			t.Logf("uncovered DoD item %s: %s (%s)", it.ID, it.Title, it.Note)
		}
	}
	if uncovered == 0 {
		t.Fatal("checklist must honestly leave netns/crash-matrix uncovered until soak harness exists")
	}
}

func TestSmallTreeFast(t *testing.T) {
	m, err := harden.CompileScale(16, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !m.AllPairsOK || m.MaxSemanticsJSON == 0 {
		t.Fatalf("%+v", m)
	}
}
