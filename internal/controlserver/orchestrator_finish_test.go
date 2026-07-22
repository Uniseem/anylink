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

func TestHandleAgentPhaseFinishesOperation(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	st := repository.New(db)
	ctx := context.Background()
	now := time.Now().UTC()
	for _, n := range []domain.Node{
		{ID: "node-a", Name: "a", TransportIP: "10.0.0.1/32", WGPublicKey: "k1", WGListenPort: 51820, State: domain.NodeOnlineUnlinked, DesiredConfigVersion: 2, CreatedAt: now},
		{ID: "node-b", Name: "b", TransportIP: "10.0.0.2/32", WGPublicKey: "k2", WGListenPort: 51820, State: domain.NodeOnlineUnlinked, DesiredConfigVersion: 2, CreatedAt: now},
	} {
		if err := st.InsertNode(ctx, nil, n); err != nil {
			t.Fatal(err)
		}
	}
	cfgA := domain.BaselineDesiredConfig("node-a", "10.0.0.1/32", 51820)
	cfgA.ConfigVersion = 2
	cfgB := domain.BaselineDesiredConfig("node-b", "10.0.0.2/32", 51820)
	cfgB.ConfigVersion = 2
	if err := st.PublishPreparedConfigs(ctx, map[domain.NodeID]*domain.DesiredConfig{
		"node-a": cfgA, "node-b": cfgB,
	}); err != nil {
		t.Fatal(err)
	}
	opID := domain.OperationID("op-finish")
	if err := st.InsertOperation(ctx, nil, domain.Operation{
		ID: opID, Type: domain.OpTypeActivateLogicalNet, State: domain.OpPreparing,
		RequestJSON: `{"logical_network_id":"net-1","activation_order":["node-a","node-b"]}`,
		CreatedAt:   now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []domain.NodeID{"node-a", "node-b"} {
		if err := st.InsertOperationParticipant(ctx, nil, domain.OperationParticipant{
			OperationID: opID, NodeID: id, Phase: domain.PhaseActivating, UpdatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
	}
	orch := &controlserver.Orchestrator{Store: st}
	if err := orch.HandleAgentPhase(ctx, "node-a", domain.AgentTxCommitted, 2, opID); err != nil {
		t.Fatal(err)
	}
	op, err := st.GetOperation(ctx, opID)
	if err != nil {
		t.Fatal(err)
	}
	if op.State.IsTerminal() {
		t.Fatalf("should not finish until all committed, state=%s", op.State)
	}
	if err := orch.HandleAgentPhase(ctx, "node-b", domain.AgentTxCommitted, 2, opID); err != nil {
		t.Fatal(err)
	}
	op, err = st.GetOperation(ctx, opID)
	if err != nil {
		t.Fatal(err)
	}
	if op.State != domain.OpSucceeded {
		t.Fatalf("state=%s want succeeded", op.State)
	}
	cmd, err := orch.HeartbeatCommand(ctx, "node-a", 2, domain.AgentTxCommitted, 2, opID)
	if err != nil {
		t.Fatal(err)
	}
	if cmd == nil || cmd.Action != domain.ConfigCmdCommit {
		t.Fatalf("expected commit after terminal op, got %#v", cmd)
	}
}
