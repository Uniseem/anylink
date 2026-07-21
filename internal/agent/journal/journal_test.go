package journal_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"anylink/internal/agent/journal"
	"anylink/internal/storage/atomicfile"
)

func TestSaveLoadRecover(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "config")
	st := &journal.Store{Dir: dir}
	tx := journal.Transaction{
		NetworkID: "net", NodeID: 7, Epoch: 12, Phase: journal.PhasePrepared,
		OldVersion: 42, NewVersion: 43, LastCommandID: "cmd-1",
	}
	if err := st.Save(tx); err != nil {
		t.Fatal(err)
	}
	got, err := st.Load()
	if err != nil || got == nil || got.Phase != journal.PhasePrepared {
		t.Fatalf("%+v %v", got, err)
	}
	act := journal.Recover(got)
	if !act.LoadOldConfig || !act.WaitController {
		t.Fatalf("%+v", act)
	}
	if err := st.Clear(); err != nil {
		t.Fatal(err)
	}
	got, err = st.Load()
	if err != nil || got != nil {
		t.Fatalf("idle expected")
	}
	if !journal.Recover(nil).LoadActiveRef {
		t.Fatal("idle loads active.ref")
	}
}

func TestCrashAfterFsyncNoFalseSuccess(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "config")
	boom := errors.New("crash")
	st := &journal.Store{Dir: dir, Hooks: atomicfile.Hooks{
		AfterFsyncTemp: func(string) error { return boom },
	}}
	err := st.Save(journal.Transaction{Phase: journal.PhaseActivated, NetworkID: "n", NodeID: 1})
	if !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "transaction.json")); !os.IsNotExist(err) {
		t.Fatal("must not claim durable phase")
	}
}

func TestRecoverMatrix(t *testing.T) {
	cases := []struct {
		phase journal.Phase
		check func(journal.RecoveryAction) bool
	}{
		{journal.PhaseActivated, func(a journal.RecoveryAction) bool { return a.LoadTransition && a.LoadNewConfig }},
		{journal.PhaseRollingBack, func(a journal.RecoveryAction) bool { return a.LoadOldConfig && a.ContinueCleanup }},
		{journal.PhaseCommitted, func(a journal.RecoveryAction) bool { return a.LoadNewConfig && a.ContinueCleanup }},
	}
	for _, c := range cases {
		a := journal.Recover(&journal.Transaction{Phase: c.phase})
		if !c.check(a) {
			t.Fatalf("%s: %+v", c.phase, a)
		}
	}
}
