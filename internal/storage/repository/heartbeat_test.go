package repository_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/storage/repository"
	"github.com/FengYuchen1314/anylink/internal/storage/sqlite"
)

func TestRecordHeartbeatRejectsDeletedNode(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	st := repository.New(db)
	ctx := context.Background()
	now := time.Now().UTC()
	node := domain.Node{
		ID: "node-a", Name: "a", TransportIP: "10.0.0.1/32", WGPublicKey: "key",
		WGListenPort: 51820, State: domain.NodeOnlineUnlinked, CreatedAt: now,
	}
	if err := st.InsertNode(ctx, nil, node); err != nil {
		t.Fatal(err)
	}
	if err := st.SoftDeleteNode(ctx, node.ID, now); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordHeartbeat(ctx, node.ID, 1, "test", now.Add(time.Second)); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("error=%v, want sql.ErrNoRows", err)
	}
}
