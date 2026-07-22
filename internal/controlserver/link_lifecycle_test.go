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

func TestLogicalNetworkDeleteFinalizesTopologyAndReleasesLink(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	st := repository.New(db)
	ctx := context.Background()
	now := time.Now().UTC()
	for _, node := range []domain.Node{
		{ID: "node-a", Name: "a", TransportIP: "10.0.0.1/32", WGPublicKey: "k1", WGListenPort: 51820, State: domain.NodeOnlineLinked, CreatedAt: now},
		{ID: "node-b", Name: "b", TransportIP: "10.0.0.2/32", WGPublicKey: "k2", WGListenPort: 51820, State: domain.NodeOnlineLinked, CreatedAt: now},
	} {
		if err := st.InsertNode(ctx, nil, node); err != nil {
			t.Fatal(err)
		}
	}
	link := domain.PhysicalLink{
		ID: "link-ab", InitiatorNodeID: "node-a", ListenerNodeID: "node-b",
		Endpoint: domain.Endpoint{Host: "198.51.100.10", Port: 51820}, State: domain.LinkInUse, CreatedAt: now,
	}
	if err := st.InsertPhysicalLink(ctx, nil, link); err != nil {
		t.Fatal(err)
	}
	network := domain.LogicalNetwork{ID: "net-a", Name: "net", CIDR: "10.20.0.0/24", State: domain.NetworkDeleting, CreatedAt: now}
	if err := st.InsertLogicalNetwork(ctx, nil, network); err != nil {
		t.Fatal(err)
	}
	for _, member := range []domain.Member{
		{NetworkID: network.ID, NodeID: "node-a", OverlayIP: "10.20.0.1/32", JoinedAt: now},
		{NetworkID: network.ID, NodeID: "node-b", OverlayIP: "10.20.0.2/32", JoinedAt: now},
	} {
		if err := st.InsertMember(ctx, nil, member); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.InsertEdge(ctx, nil, domain.Edge{NetworkID: network.ID, PhysicalLinkID: link.ID, AddedAt: now}); err != nil {
		t.Fatal(err)
	}
	lc := &controlserver.LinkLifecycle{Store: st}
	lc.OnOperationSucceeded(ctx, &domain.Operation{Type: domain.OpTypeDeleteLogicalNet, RequestJSON: `{"logical_network_id":"net-a"}`})
	gotNetwork, err := st.GetLogicalNetwork(ctx, network.ID)
	if err != nil || gotNetwork.State != domain.NetworkDeleted || gotNetwork.DeletedAt == nil {
		t.Fatalf("network=%+v err=%v", gotNetwork, err)
	}
	if members, err := st.ListLiveMembers(ctx, network.ID); err != nil || len(members) != 0 {
		t.Fatalf("members=%v err=%v", members, err)
	}
	if edges, err := st.ListLiveEdges(ctx, network.ID); err != nil || len(edges) != 0 {
		t.Fatalf("edges=%v err=%v", edges, err)
	}
	gotLink, err := st.GetPhysicalLink(ctx, link.ID)
	if err != nil || gotLink.State != domain.LinkReadyUnused {
		t.Fatalf("link=%+v err=%v", gotLink, err)
	}
}

func TestLeafLifecycleTracksPhysicalLinkUse(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	st := repository.New(db)
	ctx := context.Background()
	now := time.Now().UTC()
	for _, node := range []domain.Node{
		{ID: "node-a", Name: "a", TransportIP: "10.0.0.1/32", WGPublicKey: "k1", WGListenPort: 51820, State: domain.NodeOnlineLinked, CreatedAt: now},
		{ID: "node-b", Name: "b", TransportIP: "10.0.0.2/32", WGPublicKey: "k2", WGListenPort: 51820, State: domain.NodeOnlineLinked, CreatedAt: now},
	} {
		if err := st.InsertNode(ctx, nil, node); err != nil {
			t.Fatal(err)
		}
	}
	link := domain.PhysicalLink{
		ID: "link-ab", InitiatorNodeID: "node-a", ListenerNodeID: "node-b",
		Endpoint: domain.Endpoint{Host: "198.51.100.10", Port: 51820}, State: domain.LinkReadyUnused, CreatedAt: now,
	}
	if err := st.InsertPhysicalLink(ctx, nil, link); err != nil {
		t.Fatal(err)
	}
	network := domain.LogicalNetwork{ID: "net-a", Name: "net", CIDR: "10.20.0.0/24", State: domain.NetworkActive, CreatedAt: now}
	if err := st.InsertLogicalNetwork(ctx, nil, network); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertMember(ctx, nil, domain.Member{NetworkID: network.ID, NodeID: "node-a", OverlayIP: "10.20.0.1/32", JoinedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertMember(ctx, nil, domain.Member{NetworkID: network.ID, NodeID: "node-b", OverlayIP: "10.20.0.2/32", JoinedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertEdge(ctx, nil, domain.Edge{NetworkID: network.ID, PhysicalLinkID: link.ID, AddedAt: now}); err != nil {
		t.Fatal(err)
	}
	lc := &controlserver.LinkLifecycle{Store: st}
	lc.OnOperationSucceeded(ctx, &domain.Operation{Type: domain.OpTypeAddLeaf, RequestJSON: `{"physical_link_id":"link-ab"}`})
	if got, err := st.GetPhysicalLink(ctx, link.ID); err != nil || got.State != domain.LinkInUse {
		t.Fatalf("after add link=%+v err=%v", got, err)
	}
	if err := st.RemoveNetworkMember(ctx, network.ID, "node-b", now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	lc.OnOperationSucceeded(ctx, &domain.Operation{Type: domain.OpTypeRemoveLeaf, RequestJSON: `{"physical_link_id":"link-ab"}`})
	if got, err := st.GetPhysicalLink(ctx, link.ID); err != nil || got.State != domain.LinkReadyUnused {
		t.Fatalf("after remove link=%+v err=%v", got, err)
	}
}
