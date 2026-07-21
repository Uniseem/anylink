package replay_test

import (
	"testing"

	"anylink/internal/controlproto/replay"
)

func TestSeqRules(t *testing.T) {
	tr := &replay.Tracker{}
	if tr.Observe(1, "h1") != replay.Accept {
		t.Fatal("first")
	}
	if err := tr.CommitAccept(1, "h1"); err != nil {
		t.Fatal(err)
	}
	if tr.Observe(1, "h1") != replay.ReACK {
		t.Fatal("reack")
	}
	if tr.Observe(1, "other") != replay.RejectHashConflict {
		t.Fatal("hash conflict")
	}
	if tr.Observe(3, "h3") != replay.RejectGap {
		t.Fatal("gap")
	}
	if tr.Observe(0, "x") != replay.RejectStale {
		t.Fatal("stale")
	}
	if tr.Observe(2, "h2") != replay.Accept {
		t.Fatal("next")
	}
}
