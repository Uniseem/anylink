package update_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"anylink/internal/update"
)

func TestPrestageRequired(t *testing.T) {
	dir := t.TempDir()
	cache := &update.Cache{Dir: dir}
	a := []byte("agent-bin")
	d := update.DigestOf(a)
	err := update.Prestage(cache, []update.Asset{{Digest: d}})
	if !errors.Is(err, update.ErrPrestageIncomplete) {
		t.Fatalf("%v", err)
	}
	if err := update.Prestage(cache, []update.Asset{{Digest: d, Bytes: a}}); err != nil {
		t.Fatal(err)
	}
	if !cache.Has(d) {
		t.Fatal("missing")
	}
}

func TestLeafToRootOrder(t *testing.T) {
	nodes := []update.Node{
		{ID: 1, Depth: 0},
		{ID: 2, Depth: 1},
		{ID: 3, Depth: 2},
		{ID: 4, Depth: 2},
		{ID: 5, Depth: 1},
	}
	ord := update.LeafToRootOrder(nodes)
	if ord[0].Depth != 2 || ord[len(ord)-1].ID != 1 {
		t.Fatalf("%+v", ord)
	}
	layers := update.Layers(ord)
	if len(layers) != 3 || layers[0][0].Depth != 2 || layers[2][0].Depth != 0 {
		t.Fatalf("%+v", layers)
	}
}

func TestParentBlockedOnChildFailure(t *testing.T) {
	nodes := []update.Node{
		{ID: 3, Depth: 2},
		{ID: 2, Depth: 1},
		{ID: 1, Depth: 0},
	}
	p := update.NewPlanner()
	err := p.RunLayers(update.Layers(update.LeafToRootOrder(nodes)), func(n update.Node) error {
		if n.ID == 3 {
			return errors.New("boom")
		}
		t.Fatalf("must not update parent %d", n.ID)
		return nil
	})
	if !errors.Is(err, update.ErrNodeFailed) {
		t.Fatalf("%v", err)
	}
	if p.CanProceedToParent() {
		t.Fatal("should block")
	}
	if p.Updated[2] || p.Updated[1] {
		t.Fatal("parents must not update")
	}
}

func TestSlotSwitchRollbackOnHealthFail(t *testing.T) {
	root := t.TempDir()
	m := update.NewSlotManager(root, update.SlotA)
	if err := m.WriteInactive([]byte("v2")); err != nil {
		t.Fatal(err)
	}
	if err := m.Switch(false); !errors.Is(err, update.ErrHealthFailed) {
		t.Fatalf("%v", err)
	}
	if m.Current != update.SlotA || m.Running != update.SlotA {
		t.Fatalf("%v %v", m.Current, m.Running)
	}
	b, err := os.ReadFile(filepath.Join(root, "current.ref"))
	if err != nil || string(b) != "A" {
		t.Fatalf("%s %v", b, err)
	}
}

func TestSlotSwitchSuccess(t *testing.T) {
	root := t.TempDir()
	m := update.NewSlotManager(root, update.SlotA)
	_ = m.WriteInactive([]byte("v2"))
	if err := m.Switch(true); err != nil {
		t.Fatal(err)
	}
	if m.Current != update.SlotB {
		t.Fatal(m.Current)
	}
}

func TestControlBinaryAndDBRollbackTogether(t *testing.T) {
	dir := t.TempDir()
	live := filepath.Join(dir, "live.db")
	next := filepath.Join(dir, "next.db")
	_ = os.WriteFile(live, []byte("schema-v1"), 0o644)
	if err := update.PrepareCopyMigration(live, next); err != nil {
		t.Fatal(err)
	}
	// Simulate migration writing incompatible bytes on copy.
	_ = os.WriteFile(next, []byte("schema-v2-bad"), 0o644)
	c := &update.ControlUpdate{
		BinaryCurrent: "bin-v1",
		BinaryNext:    "bin-v2",
		DBCurrent:     live,
		DBNext:        next,
		ActiveBinary:  "bin-v1",
		ActiveDB:      live,
	}
	if err := c.ApplyControlSwitch(false, true); !errors.Is(err, update.ErrControlRollback) {
		t.Fatalf("%v", err)
	}
	if c.ActiveBinary != "bin-v1" || c.ActiveDB != live {
		t.Fatalf("must restore both: %+v", c)
	}
	if err := c.ApplyControlSwitch(true, false); !errors.Is(err, update.ErrControlRollback) {
		t.Fatal(err)
	}
	if c.ActiveBinary != "bin-v1" || c.ActiveDB != live {
		t.Fatal("health fail must restore both")
	}
	if err := c.ApplyControlSwitch(true, true); err != nil {
		t.Fatal(err)
	}
	if c.ActiveBinary != "bin-v2" || c.ActiveDB != next {
		t.Fatal(c)
	}
}

func TestPreconditions(t *testing.T) {
	ok := update.Preconditions{
		AllTargetsReady: true, ProtocolCompatible: true,
		AssetsPrestaged: true, DBBackupSpaceOK: true,
	}
	if err := ok.Check(); err != nil {
		t.Fatal(err)
	}
	bad := ok
	bad.OpenEpoch = true
	if !errors.Is(bad.Check(), update.ErrOpenEpoch) {
		t.Fatal(bad.Check())
	}
}
