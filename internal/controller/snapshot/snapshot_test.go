package snapshot_test

import (
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"anylink/internal/controller/snapshot"
	"anylink/internal/storage/sqlite"
)

func TestEpoch0AndConcurrentRevision(t *testing.T) {
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st := &snapshot.Store{DB: db}
	if err := st.InitializeNetwork(
		"11111111-1111-1111-1111-111111111111",
		"198.18.0.0/16", "198.19.0.0/16", 1280,
		snapshot.NodeRef{ID: 1, OverlayIP: "198.18.0.1", TransportIP: "198.19.0.1", ConfigVersion: 1},
	); err != nil {
		t.Fatal(err)
	}
	active, err := st.LoadActive()
	if err != nil || active.Revision != 0 || active.ControllerID != 1 {
		t.Fatalf("%+v %v", active, err)
	}
	var epochState string
	if err := db.SQL.QueryRow(`SELECT state FROM epochs WHERE epoch=0`).Scan(&epochState); err != nil || epochState != "finalized" {
		t.Fatal(epochState, err)
	}

	base := active
	var conflict atomic.Uint64
	var okCount atomic.Uint64
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			next := *base
			next.Revision = 1
			next.OverlayMTU = 1400
			if err := st.CommitRevision(0, next); err != nil {
				conflict.Add(1)
				return
			}
			okCount.Add(1)
		}()
	}
	wg.Wait()
	if okCount.Load() != 1 {
		t.Fatalf("exactly one commit must win, ok=%d conflict=%d", okCount.Load(), conflict.Load())
	}
	got, err := st.LoadActive()
	if err != nil || got.Revision != 1 || got.OverlayMTU != 1400 {
		t.Fatalf("%+v %v", got, err)
	}
}
