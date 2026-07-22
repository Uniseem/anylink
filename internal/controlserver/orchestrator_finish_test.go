package controlserver_test

import (
	"context"
	"fmt"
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

func TestStartConfigOperationWithoutParticipantsCompletesLifecycle(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	st := repository.New(db)
	ctx := context.Background()
	now := time.Now().UTC()
	ep := domain.ControllerEndpoint{
		ID: "cep-empty", Scheme: "https", Host: "control.example.test", Port: 8443,
		Priority: 10, State: domain.EndpointRetiring, CreatedAt: now,
	}
	if err := st.InsertControllerEndpoint(ctx, nil, ep); err != nil {
		t.Fatal(err)
	}
	orch := &controlserver.Orchestrator{Store: st}
	opID, err := orch.StartConfigOperation(ctx, domain.OpTypeRetireControllerEP,
		`{"controller_endpoint_id":"cep-empty"}`, map[domain.NodeID]*domain.DesiredConfig{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	op, err := st.GetOperation(ctx, opID)
	if err != nil || op.State != domain.OpSucceeded {
		t.Fatalf("operation=%+v err=%v", op, err)
	}
	got, err := st.GetControllerEndpoint(ctx, ep.ID)
	if err != nil || got.State != domain.EndpointRetired {
		t.Fatalf("endpoint=%+v err=%v", got, err)
	}
}

func TestLifecycleRollbackRestoresPhysicalLinkEndpoint(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	st := repository.New(db)
	ctx := context.Background()
	now := time.Now().UTC()
	for _, node := range []domain.Node{
		{ID: "node-a", Name: "a", TransportIP: "10.0.0.1/32", WGPublicKey: "a", WGListenPort: 51820, State: domain.NodeOnlineUnlinked, CreatedAt: now},
		{ID: "node-b", Name: "b", TransportIP: "10.0.0.2/32", WGPublicKey: "b", WGListenPort: 51820, State: domain.NodeOnlineUnlinked, CreatedAt: now},
	} {
		if err := st.InsertNode(ctx, nil, node); err != nil {
			t.Fatal(err)
		}
	}
	link := domain.PhysicalLink{
		ID: "link-rollback", Name: "rollback", InitiatorNodeID: "node-a", ListenerNodeID: "node-b",
		Endpoint:            domain.Endpoint{Host: "new.example.test", Port: 51821},
		PersistentKeepalive: 25, State: domain.LinkUpdating, CreatedAt: now,
	}
	if err := st.InsertPhysicalLink(ctx, nil, link); err != nil {
		t.Fatal(err)
	}
	(&controlserver.LinkLifecycle{Store: st}).OnOperationRolledBack(ctx, &domain.Operation{
		Type:        domain.OpTypeUpdateLinkEndpoint,
		RequestJSON: `{"physical_link_id":"link-rollback","previous_link_state":"ready_unused","previous_endpoint_host":"old.example.test","previous_endpoint_port":51820}`,
	})
	got, err := st.GetPhysicalLink(ctx, link.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != domain.LinkReadyUnused || got.Endpoint.Host != "old.example.test" || got.Endpoint.Port != 51820 {
		t.Fatalf("link was not restored: %+v", got)
	}
}

func TestAgentFailureStartsAndFinishesGlobalRollback(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	st := repository.New(db)
	ctx := context.Background()
	now := time.Now().UTC()
	for _, node := range []domain.Node{
		{ID: "node-a", Name: "a", TransportIP: "10.0.0.1/32", WGPublicKey: "a", WGListenPort: 51820, State: domain.NodeOnlineUnlinked, CreatedAt: now},
		{ID: "node-b", Name: "b", TransportIP: "10.0.0.2/32", WGPublicKey: "b", WGListenPort: 51820, State: domain.NodeOnlineUnlinked, CreatedAt: now},
	} {
		if err := st.InsertNode(ctx, nil, node); err != nil {
			t.Fatal(err)
		}
	}
	opID := domain.OperationID("op-agent-failure")
	if err := st.InsertOperation(ctx, nil, domain.Operation{
		ID: opID, Type: domain.OpTypeActivateLogicalNet, State: domain.OpPreparing,
		RequestJSON: `{"activation_order":["node-a","node-b"]}`, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	for _, nodeID := range []domain.NodeID{"node-a", "node-b"} {
		if err := st.InsertOperationParticipant(ctx, nil, domain.OperationParticipant{
			OperationID: opID, NodeID: nodeID, Phase: domain.PhasePending, UpdatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
	}
	orch := &controlserver.Orchestrator{Store: st}
	if err := orch.HandleAgentPhase(ctx, "node-a", domain.AgentTxFailed, 2, opID); err != nil {
		t.Fatal(err)
	}
	op, err := st.GetOperation(ctx, opID)
	if err != nil || op.State != domain.OpRollingBack {
		t.Fatalf("operation=%+v err=%v", op, err)
	}
	participants, err := st.ListOperationParticipants(ctx, opID)
	if err != nil {
		t.Fatal(err)
	}
	phases := map[domain.NodeID]domain.ParticipantPhase{}
	for _, participant := range participants {
		phases[participant.NodeID] = participant.Phase
	}
	if phases["node-a"] != domain.PhaseFailed || phases["node-b"] != domain.PhaseRolledBack {
		t.Fatalf("phases=%v", phases)
	}
	openOp, openParticipant, err := st.GetOpenParticipantForNode(ctx, "node-a")
	if err != nil || openOp == nil || openParticipant == nil || openOp.ID != opID || openParticipant.Phase != domain.PhaseFailed {
		t.Fatalf("failed rollback participant was not discoverable: op=%+v participant=%+v err=%v", openOp, openParticipant, err)
	}
	if err := orch.HandleAgentPhase(ctx, "node-a", domain.AgentTxRollingBack, 1, opID); err != nil {
		t.Fatal(err)
	}
	op, err = st.GetOperation(ctx, opID)
	if err != nil || op.State != domain.OpRolledBack {
		t.Fatalf("completed rollback operation=%+v err=%v", op, err)
	}
}

func TestStartConfigOperationRejectsNodeInOpenOperationAfterCommit(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	st := repository.New(db)
	ctx := context.Background()
	now := time.Now().UTC()
	node := domain.Node{ID: "node-a", Name: "a", TransportIP: "10.0.0.1/32", WGPublicKey: "a", WGListenPort: 51820, State: domain.NodeOnlineUnlinked, CreatedAt: now}
	if err := st.InsertNode(ctx, nil, node); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertOperation(ctx, nil, domain.Operation{
		ID: "op-existing", Type: domain.OpTypeActivateLogicalNet, State: domain.OpPreparing,
		RequestJSON: `{}`, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertOperationParticipant(ctx, nil, domain.OperationParticipant{
		OperationID: "op-existing", NodeID: node.ID, Phase: domain.PhaseCommitted, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	cfg := domain.BaselineDesiredConfig(string(node.ID), node.TransportIP, node.WGListenPort)
	orch := &controlserver.Orchestrator{Store: st}
	if _, err := orch.StartConfigOperation(ctx, domain.OpTypeActivateLogicalNet, `{}`, map[domain.NodeID]*domain.DesiredConfig{node.ID: cfg}, []domain.NodeID{node.ID}); err == nil {
		t.Fatal("expected overlapping operation rejection")
	}
}

func TestNonParticipantCannotTriggerOperationRollback(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	st := repository.New(db)
	ctx := context.Background()
	now := time.Now().UTC()
	for index, nodeID := range []domain.NodeID{"node-a", "node-outsider"} {
		if err := st.InsertNode(ctx, nil, domain.Node{
			ID: nodeID, Name: string(nodeID), TransportIP: fmt.Sprintf("10.0.0.%d/32", index+1), WGPublicKey: string(nodeID),
			WGListenPort: 51820, State: domain.NodeOnlineUnlinked, CreatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
	}
	opID := domain.OperationID("op-protected")
	if err := st.InsertOperation(ctx, nil, domain.Operation{
		ID: opID, Type: domain.OpTypeActivateLogicalNet, State: domain.OpPreparing,
		RequestJSON: `{}`, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertOperationParticipant(ctx, nil, domain.OperationParticipant{
		OperationID: opID, NodeID: "node-a", Phase: domain.PhasePending, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	orch := &controlserver.Orchestrator{Store: st}
	if err := orch.HandleAgentPhase(ctx, "node-outsider", domain.AgentTxFailed, 2, opID); err == nil {
		t.Fatal("expected non-participant rejection")
	}
	op, err := st.GetOperation(ctx, opID)
	if err != nil || op.State != domain.OpPreparing {
		t.Fatalf("operation=%+v err=%v", op, err)
	}
}
