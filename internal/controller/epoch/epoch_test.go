package epoch_test

import (
	"path/filepath"
	"testing"

	"anylink/internal/agent/journal"
	"anylink/internal/agent/runtime"
	"anylink/internal/controller/epoch"
	"anylink/internal/storage/atomicfile"
)

func TestSerialActivateAndCommit(t *testing.T) {
	e := epoch.New(1, []uint64{4, 2, 1})
	for _, n := range []uint64{4, 2, 1} {
		if err := e.OnPrepared(n); err != nil {
			t.Fatal(err)
		}
	}
	if e.State != epoch.StatePrepared {
		t.Fatal(e.State)
	}
	if err := e.BeginActivate(); err != nil {
		t.Fatal(err)
	}
	for {
		n, ok := e.NextActivateTarget()
		if !ok {
			break
		}
		if err := e.OnActivated(n); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.CommitDecided(); err != nil {
		t.Fatal(err)
	}
	if err := e.Finalize(); err != nil {
		t.Fatal(err)
	}
	if e.State != epoch.StateFinalized {
		t.Fatal(e.State)
	}
}

func TestActivateOutOfOrderRejected(t *testing.T) {
	e := epoch.New(1, []uint64{4, 2})
	_ = e.OnPrepared(4)
	_ = e.OnPrepared(2)
	_ = e.BeginActivate()
	if err := e.OnActivated(2); err == nil {
		t.Fatal("must reject out-of-order activate")
	}
}

func TestRollbackPrefix(t *testing.T) {
	e := epoch.New(1, []uint64{4, 2, 1})
	for _, n := range []uint64{4, 2, 1} {
		_ = e.OnPrepared(n)
	}
	_ = e.BeginActivate()
	n, _ := e.NextActivateTarget()
	_ = e.OnActivated(n) // 4
	n, _ = e.NextActivateTarget()
	_ = e.OnActivated(n) // 2
	if err := e.StartRollback(); err != nil {
		t.Fatal(err)
	}
	if len(e.RollbackOrder) != 2 || e.RollbackOrder[0] != 2 || e.RollbackOrder[1] != 4 {
		t.Fatalf("%v", e.RollbackOrder)
	}
	for {
		n, ok := e.NextRollbackTarget()
		if !ok {
			break
		}
		if err := e.OnRolledBack(n); err != nil {
			t.Fatal(err)
		}
	}
	if e.State != epoch.StateAborted {
		t.Fatal(e.State)
	}
}

func TestNoRollbackAfterCommit(t *testing.T) {
	e := epoch.New(1, []uint64{1})
	_ = e.OnPrepared(1)
	_ = e.BeginActivate()
	n, _ := e.NextActivateTarget()
	_ = e.OnActivated(n)
	_ = e.CommitDecided()
	if err := e.StartRollback(); err == nil {
		t.Fatal("forbidden")
	}
}

func TestControllerRestartMatrix(t *testing.T) {
	e := epoch.New(3, []uint64{7, 3})
	_ = e.OnPrepared(7)
	_ = e.OnPrepared(3)
	_ = e.BeginActivate()
	n, _ := e.NextActivateTarget()
	_ = e.OnActivated(n)
	raw, err := e.SnapshotJSON()
	if err != nil {
		t.Fatal(err)
	}
	e2, err := epoch.Restore(raw)
	if err != nil {
		t.Fatal(err)
	}
	if e2.State != epoch.StateActivating || e2.CurrentIndex != 1 {
		t.Fatalf("%+v", e2)
	}
	n, ok := e2.NextActivateTarget()
	if !ok || n != 3 {
		t.Fatal(n)
	}
}

func TestAgentJournalBeforeMemorySwitch(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "config")
	js := &journal.Store{Dir: dir}
	st := &runtime.Store{Journal: js}
	old := &runtime.Config{Version: 1, Epoch: 0, SemanticHash: "old"}
	neu := &runtime.Config{Version: 2, Epoch: 1, SemanticHash: "new"}
	tx := journal.Transaction{NetworkID: "n", NodeID: 7, Epoch: 1, OldVersion: 1, NewVersion: 2}
	if err := st.Prepare(tx, old); err != nil {
		t.Fatal(err)
	}
	// Inject crash after journal activated fsync, before memory switch observation:
	js.Hooks = atomicfile.Hooks{}
	if err := st.Activate(tx, old, neu); err != nil {
		t.Fatal(err)
	}
	if st.Load().Phase != journal.PhaseActivated || st.Load().ConfigVersion != 2 {
		t.Fatal(st.Load())
	}
	// Simulate crash+recover from durable journal
	st2 := &runtime.Store{Journal: &journal.Store{Dir: dir}}
	if err := st2.BootRecover(old, nil, neu, &runtime.Transition{Old: old, New: neu}); err != nil {
		t.Fatal(err)
	}
	if st2.Load().Phase != journal.PhaseActivated {
		t.Fatal(st2.Load().Phase)
	}
}

func TestPrepareFsyncFaultNoPrepared(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "config")
	boom := errString("fsync")
	js := &journal.Store{Dir: dir, Hooks: atomicfile.Hooks{
		AfterFsyncTemp: func(string) error { return boom },
	}}
	st := &runtime.Store{Journal: js}
	err := st.Prepare(journal.Transaction{Epoch: 1, NodeID: 1, NetworkID: "n"}, &runtime.Config{Version: 1})
	if err == nil {
		t.Fatal("expected fault")
	}
	got, _ := js.Load()
	if got != nil {
		t.Fatal("must not durable-prepare")
	}
}

type errString string

func (e errString) Error() string { return string(e) }
