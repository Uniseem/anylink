package controlserver_test

import (
	"context"
	"testing"
	"time"

	"github.com/FengYuchen1314/anylink/internal/controlserver"
	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/storage/repository"
	"github.com/FengYuchen1314/anylink/internal/storage/sqlite"
)

func TestLinkLifecycleHandshake(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	st := repository.New(db)
	ctx := context.Background()
	now := time.Now().UTC()
	if err := st.InsertNode(ctx, nil, domain.Node{
		ID: "node-a", Name: "a", TransportIP: "10.0.0.1/32",
		WGPublicKey: "k1", WGListenPort: 51820, State: domain.NodeOnlineUnlinked, CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertNode(ctx, nil, domain.Node{
		ID: "node-b", Name: "b", TransportIP: "10.0.0.2/32",
		WGPublicKey: "k2", WGListenPort: 51820, State: domain.NodeOnlineUnlinked, CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	link := domain.PhysicalLink{
		ID: "link-ab", InitiatorNodeID: "node-a", ListenerNodeID: "node-b",
		Endpoint: domain.Endpoint{Host: "1.2.3.4", Port: 51820},
		State:    domain.LinkHandshaking, CreatedAt: now,
	}
	if err := st.InsertPhysicalLink(ctx, nil, link); err != nil {
		t.Fatal(err)
	}
	lc := &controlserver.LinkLifecycle{Store: st}
	if err := lc.RecordPeerHandshake(ctx, "node-a", "node-b", now); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetPhysicalLink(ctx, "link-ab")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != domain.LinkHandshaking {
		t.Fatalf("state after one ack=%q", got.State)
	}
	if err := lc.RecordPeerHandshake(ctx, "node-b", "node-a", now); err != nil {
		t.Fatal(err)
	}
	got, err = st.GetPhysicalLink(ctx, "link-ab")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != domain.LinkReadyUnused {
		t.Fatalf("state=%q", got.State)
	}
}

func TestLinkLifecycleEndpointUpdateRestoresPriorState(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	st := repository.New(db)
	ctx := context.Background()
	now := time.Now().UTC()
	if err := st.InsertNode(ctx, nil, domain.Node{
		ID: "node-a", Name: "a", TransportIP: "10.0.0.1/32",
		WGPublicKey: "k1", WGListenPort: 51820, State: domain.NodeOnlineUnlinked, CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertNode(ctx, nil, domain.Node{
		ID: "node-b", Name: "b", TransportIP: "10.0.0.2/32",
		WGPublicKey: "k2", WGListenPort: 51820, State: domain.NodeOnlineUnlinked, CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	link := domain.PhysicalLink{
		ID: "link-ab", InitiatorNodeID: "node-a", ListenerNodeID: "node-b",
		Endpoint: domain.Endpoint{Host: "1.2.3.4", Port: 51820},
		State:    domain.LinkUpdating, CreatedAt: now,
	}
	if err := st.InsertPhysicalLink(ctx, nil, link); err != nil {
		t.Fatal(err)
	}
	lc := &controlserver.LinkLifecycle{Store: st}
	op := &domain.Operation{
		Type:        domain.OpTypeUpdateLinkEndpoint,
		RequestJSON: `{"physical_link_id":"link-ab","previous_link_state":"ready_unused"}`,
	}
	lc.OnOperationSucceeded(ctx, op)
	got, err := st.GetPhysicalLink(ctx, "link-ab")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != domain.LinkReadyUnused {
		t.Fatalf("state=%q want ready_unused", got.State)
	}
}
