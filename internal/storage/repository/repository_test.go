package repository_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/storage/repository"
	"github.com/FengYuchen1314/anylink/internal/storage/sqlite"
)

func testStore(t *testing.T) *repository.Store {
	t.Helper()
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return repository.New(db)
}

func TestInsertNodeAndLink(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	sh := domain.Node{
		ID: "node-sh", Name: "Shanghai", TransportIP: "100.127.0.1/32",
		WGPublicKey: "aa", WGListenPort: 51820, State: domain.NodeOnlineUnlinked,
		CreatedAt: now,
	}
	ix := domain.Node{
		ID: "node-ix", Name: "IX", TransportIP: "100.127.0.2/32",
		WGPublicKey: "bb", WGListenPort: 51820, State: domain.NodeOnlineUnlinked,
		CreatedAt: now,
	}
	if err := st.InsertNode(ctx, nil, sh); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertNode(ctx, nil, ix); err != nil {
		t.Fatal(err)
	}
	link := domain.PhysicalLink{
		ID: "link-1", InitiatorNodeID: "node-sh", ListenerNodeID: "node-ix",
		Endpoint:            domain.Endpoint{Host: "10.88.0.1", Port: 14304},
		PersistentKeepalive: domain.DefaultInitiatorKeepalive,
		State:               domain.LinkDraft, CreatedAt: now,
	}
	if err := st.InsertPhysicalLink(ctx, nil, link); err != nil {
		t.Fatal(err)
	}
	dup := link
	dup.ID = "link-2"
	if err := st.InsertPhysicalLink(ctx, nil, dup); !repository.IsUniqueViolation(err) {
		t.Fatalf("expected unique violation, got %v", err)
	}
	got, err := st.GetNode(ctx, "node-sh")
	if err != nil || got.Name != "Shanghai" {
		t.Fatalf("%+v %v", got, err)
	}
	links, err := st.ListLivePhysicalLinks(ctx)
	if err != nil || len(links) != 1 {
		t.Fatalf("%v %v", links, err)
	}
}

func TestWithTxRollback(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	err := st.WithTx(ctx, func(tx *sql.Tx) error {
		n := domain.Node{
			ID: "node-tx", Name: "tx", TransportIP: "100.127.0.9/32",
			WGPublicKey: "cc", WGListenPort: 51820, State: domain.NodePending,
			CreatedAt: now,
		}
		if err := st.InsertNode(ctx, tx, n); err != nil {
			return err
		}
		return errors.New("rollback")
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if _, err := st.GetNode(ctx, "node-tx"); err != sql.ErrNoRows {
		t.Fatalf("want no rows, got %v", err)
	}
}
