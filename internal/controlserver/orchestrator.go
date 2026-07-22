package controlserver

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/google/uuid"

	"github.com/FengYuchen1314/anylink/internal/compiler"
	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/operation"
	"github.com/FengYuchen1314/anylink/internal/security/sign"
	"github.com/FengYuchen1314/anylink/internal/storage/repository"
)

// Orchestrator drives PREPARE/ACTIVATE/COMMIT across operation participants (T11).
type Orchestrator struct {
	Store   *repository.Store
	SignKey ed25519.PrivateKey
	DataDir string
}

func (o *Orchestrator) signConfig(raw []byte) string {
	if len(o.SignKey) == 0 {
		return ""
	}
	return hex.EncodeToString(sign.Sign(o.SignKey, raw))
}

// StartConfigOperation stores prepared configs and opens an operation.
func (o *Orchestrator) StartConfigOperation(ctx context.Context, opType domain.OperationType, reqJSON string, configs map[domain.NodeID]*domain.DesiredConfig, order []domain.NodeID) (domain.OperationID, error) {
	if len(order) != len(configs) {
		return "", fmt.Errorf("controlserver: activation order/config participant mismatch")
	}
	seen := make(map[domain.NodeID]struct{}, len(order))
	for _, nodeID := range order {
		if configs[nodeID] == nil {
			return "", fmt.Errorf("controlserver: missing desired config for participant %s", nodeID)
		}
		if _, duplicate := seen[nodeID]; duplicate {
			return "", fmt.Errorf("controlserver: duplicate operation participant %s", nodeID)
		}
		seen[nodeID] = struct{}{}
	}
	meta := operation.ParseRequestMeta(reqJSON)
	meta.ActivationOrder = order
	reqJSON = operation.EncodeRequestMeta(meta)

	opID := domain.OperationID("op-" + uuid.NewString())
	now := time.Now().UTC()
	state := domain.OpPreparing
	if len(order) == 0 {
		state = domain.OpSucceeded
	}
	err := o.Store.WithTx(ctx, func(tx *sql.Tx) error {
		if err := o.Store.EnsureNoOpenOperationsTx(ctx, tx, order); err != nil {
			return err
		}
		if err := o.Store.PublishPreparedConfigsTx(ctx, tx, configs); err != nil {
			return err
		}
		if err := o.Store.InsertOperation(ctx, tx, domain.Operation{
			ID: opID, Type: opType, State: state,
			RequestJSON: reqJSON, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			return err
		}
		for _, nodeID := range order {
			if err := o.Store.InsertOperationParticipant(ctx, tx, domain.OperationParticipant{
				OperationID: opID, NodeID: nodeID, Phase: domain.PhasePending, UpdatedAt: now,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(order) == 0 {
		(&LinkLifecycle{Store: o.Store, DataDir: o.DataDir}).OnOperationSucceeded(ctx, &domain.Operation{
			ID: opID, Type: opType, State: state, RequestJSON: reqJSON, CreatedAt: now, UpdatedAt: now,
		})
	}
	return opID, nil
}

// HeartbeatCommand decides the next config command for a node.
func (o *Orchestrator) HeartbeatCommand(ctx context.Context, nodeID domain.NodeID, applied int64, txPhase domain.AgentTransactionPhase, txVersion int64, opID domain.OperationID) (*domain.ConfigCommand, error) {
	op, part, err := o.Store.GetOpenParticipantForNode(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	if op != nil && part != nil {
		if op.State == domain.OpRollingBack {
			return o.commandForRollback(ctx, nodeID, op, part)
		}
		return o.commandForOperation(ctx, nodeID, applied, txPhase, txVersion, op, part)
	}
	// Operation already terminal, but agent still awaits COMMIT to clear local tx.
	if opID != "" && (txPhase == domain.AgentTxCommitted || txPhase == domain.AgentTxRollingBack) {
		return &domain.ConfigCommand{OperationID: opID, Action: domain.ConfigCmdCommit}, nil
	}
	node, err := o.Store.GetNode(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	if node.DesiredConfigVersion <= applied {
		return &domain.ConfigCommand{Action: domain.ConfigCmdNone}, nil
	}
	raw, hash, err := o.Store.GetNodeConfig(ctx, nodeID, node.DesiredConfigVersion)
	if err != nil || len(raw) == 0 {
		return &domain.ConfigCommand{Action: domain.ConfigCmdNone}, nil
	}
	return &domain.ConfigCommand{
		Action: domain.ConfigCmdApply, ConfigVersion: node.DesiredConfigVersion,
		DesiredConfig: json.RawMessage(raw), ConfigHash: hash, Signature: o.signConfig(raw),
	}, nil
}

func (o *Orchestrator) commandForOperation(ctx context.Context, nodeID domain.NodeID, applied int64, txPhase domain.AgentTransactionPhase, txVersion int64, op *domain.Operation, part *domain.OperationParticipant) (*domain.ConfigCommand, error) {
	_ = applied
	if txPhase == domain.AgentTxPrepared && part.Phase == domain.PhasePending {
		_ = o.Store.UpdateParticipantPhase(ctx, nil, op.ID, nodeID, domain.PhasePrepared, "")
		part.Phase = domain.PhasePrepared
	}
	if txPhase == domain.AgentTxCommitted && part.Phase == domain.PhaseActivating {
		_ = o.Store.UpdateParticipantPhase(ctx, nil, op.ID, nodeID, domain.PhaseCommitted, "")
		part.Phase = domain.PhaseCommitted
	}
	cfgVersion := txVersion
	if cfgVersion == 0 {
		node, _ := o.Store.GetNode(ctx, nodeID)
		if node != nil {
			cfgVersion = node.DesiredConfigVersion
		}
	}
	raw, hash, err := o.Store.GetNodeConfig(ctx, nodeID, cfgVersion)
	if err != nil {
		return nil, err
	}
	cmd := &domain.ConfigCommand{
		OperationID: op.ID, ConfigVersion: cfgVersion,
		DesiredConfig: json.RawMessage(raw), ConfigHash: hash, Signature: o.signConfig(raw),
	}
	meta := operation.ParseRequestMeta(op.RequestJSON)
	phases := o.participantPhaseMap(ctx, op.ID)
	next, hasNext := operation.NextActivatable(meta.ActivationOrder, phases)

	switch part.Phase {
	case domain.PhasePending:
		cmd.Action = domain.ConfigCmdPrepare
	case domain.PhasePrepared:
		if txPhase == domain.AgentTxCommitted {
			cmd.Action = domain.ConfigCmdCommit
		} else if hasNext && next == nodeID {
			cmd.Action = domain.ConfigCmdActivate
			_ = o.Store.UpdateParticipantPhase(ctx, nil, op.ID, nodeID, domain.PhaseActivating, "")
		} else {
			cmd.Action = domain.ConfigCmdNone
		}
	case domain.PhaseActivating:
		switch txPhase {
		case domain.AgentTxCommitted, domain.AgentTxRollingBack:
			cmd.Action = domain.ConfigCmdCommit
		default:
			cmd.Action = domain.ConfigCmdActivate
		}
	case domain.PhaseCommitted:
		// Keep issuing COMMIT until the agent clears its local transaction.
		if txPhase == domain.AgentTxCommitted || txPhase == domain.AgentTxRollingBack {
			cmd.Action = domain.ConfigCmdCommit
		} else {
			cmd.Action = domain.ConfigCmdNone
		}
	case domain.PhaseRolledBack:
		cmd.Action = domain.ConfigCmdCommit
	default:
		cmd.Action = domain.ConfigCmdNone
	}
	o.tryFinishOperation(ctx, op.ID)
	return cmd, nil
}

func (o *Orchestrator) commandForRollback(ctx context.Context, nodeID domain.NodeID, op *domain.Operation, part *domain.OperationParticipant) (*domain.ConfigCommand, error) {
	if part.Phase == domain.PhasePending {
		_ = o.Store.UpdateParticipantPhase(ctx, nil, op.ID, nodeID, domain.PhaseRolledBack, "")
		o.tryFinishRollback(ctx, op.ID)
		return &domain.ConfigCommand{OperationID: op.ID, Action: domain.ConfigCmdCommit}, nil
	}
	if part.Phase == domain.PhaseRolledBack {
		o.tryFinishRollback(ctx, op.ID)
		return &domain.ConfigCommand{OperationID: op.ID, Action: domain.ConfigCmdCommit}, nil
	}
	meta := operation.ParseRequestMeta(op.RequestJSON)
	phases := o.participantPhaseMap(ctx, op.ID)
	order := operation.RollbackOrder(meta.ActivationOrder)
	var target domain.NodeID
	for _, id := range order {
		ph := phases[id]
		if ph == domain.PhaseCommitted || ph == domain.PhaseActivating || ph == domain.PhasePrepared || ph == domain.PhaseFailed {
			target = id
			break
		}
	}
	cmd := &domain.ConfigCommand{OperationID: op.ID, Action: domain.ConfigCmdNone}
	if target == "" {
		o.tryFinishRollback(ctx, op.ID)
		return cmd, nil
	}
	if target != nodeID {
		return cmd, nil
	}
	node, _ := o.Store.GetNode(ctx, nodeID)
	if node == nil {
		return cmd, nil
	}
	current := node.DesiredConfigVersion
	if current == 0 {
		current = node.AppliedConfigVersion
	}
	prev, err := o.Store.PreviousActiveConfigVersion(ctx, nodeID, current)
	if err != nil {
		return cmd, err
	}
	if prev == 0 {
		prev = node.AppliedConfigVersion
	}
	if prev == 0 || prev == current {
		// Nothing meaningful to restore; mark rolled back so the op can finish.
		_ = o.Store.UpdateParticipantPhase(ctx, nil, op.ID, nodeID, domain.PhaseRolledBack, "")
		return &domain.ConfigCommand{OperationID: op.ID, Action: domain.ConfigCmdCommit}, nil
	}
	raw, hash, err := o.Store.GetNodeConfig(ctx, nodeID, prev)
	if err != nil {
		return cmd, err
	}
	cmd.Action = domain.ConfigCmdRollback
	cmd.ConfigVersion = prev
	cmd.DesiredConfig = json.RawMessage(raw)
	cmd.ConfigHash = hash
	cmd.Signature = o.signConfig(raw)
	return cmd, nil
}

func (o *Orchestrator) participantPhaseMap(ctx context.Context, opID domain.OperationID) map[domain.NodeID]domain.ParticipantPhase {
	out := map[domain.NodeID]domain.ParticipantPhase{}
	parts, err := o.Store.ListOperationParticipants(ctx, opID)
	if err != nil {
		fmt.Fprintln(os.Stderr, "controlserver: participantPhaseMap:", err)
		return out
	}
	for _, p := range parts {
		out[p.NodeID] = p.Phase
	}
	return out
}

func (o *Orchestrator) tryFinishOperation(ctx context.Context, opID domain.OperationID) {
	parts, err := o.Store.ListOperationParticipants(ctx, opID)
	if err != nil {
		return
	}
	allCommitted := len(parts) > 0
	for _, p := range parts {
		if p.Phase != domain.PhaseCommitted {
			allCommitted = false
			break
		}
	}
	if !allCommitted {
		return
	}
	op, err := o.Store.GetOperation(ctx, opID)
	if err != nil || op == nil {
		return
	}
	if err := o.Store.WithTx(ctx, func(tx *sql.Tx) error {
		for _, p := range parts {
			node, _ := o.Store.GetNodeTx(ctx, tx, p.NodeID)
			if node == nil {
				continue
			}
			if err := o.Store.PromoteNodeConfigState(ctx, tx, p.NodeID, node.DesiredConfigVersion); err != nil {
				return err
			}
		}
		if err := o.Store.UpdateOperationState(ctx, tx, opID, domain.OpCommitDecided, `{}`); err != nil {
			return err
		}
		return o.Store.UpdateOperationState(ctx, tx, opID, domain.OpSucceeded, `{}`)
	}); err != nil {
		return
	}
	(&LinkLifecycle{Store: o.Store, DataDir: o.DataDir}).OnOperationSucceeded(ctx, op)
}

func (o *Orchestrator) tryFinishRollback(ctx context.Context, opID domain.OperationID) {
	parts, _ := o.Store.ListOperationParticipants(ctx, opID)
	allDone := len(parts) > 0
	for _, p := range parts {
		if p.Phase != domain.PhaseRolledBack {
			allDone = false
			break
		}
	}
	if !allDone {
		return
	}
	for _, p := range parts {
		node, _ := o.Store.GetNode(ctx, p.NodeID)
		if node == nil || node.DesiredConfigVersion == 0 {
			continue
		}
		_ = o.Store.RevertPreparedConfig(ctx, nil, p.NodeID, node.DesiredConfigVersion)
	}
	_ = o.Store.UpdateOperationState(ctx, nil, opID, domain.OpRolledBack, `{}`)
	if op, err := o.Store.GetOperation(ctx, opID); err == nil && op != nil {
		(&LinkLifecycle{Store: o.Store, DataDir: o.DataDir}).OnOperationRolledBack(ctx, op)
	}
}

// HandleAgentPhase updates participant tracking from heartbeat reports.
func (o *Orchestrator) HandleAgentPhase(ctx context.Context, nodeID domain.NodeID, phase domain.AgentTransactionPhase, version int64, opID domain.OperationID) error {
	if phase == domain.AgentTxNone || opID == "" {
		return nil
	}
	lc := &LinkLifecycle{Store: o.Store}
	op, _ := o.Store.GetOperation(ctx, opID)
	if op == nil || op.State.IsTerminal() {
		return nil
	}
	participants, err := o.Store.ListOperationParticipants(ctx, opID)
	if err != nil {
		return err
	}
	isParticipant := false
	for _, participant := range participants {
		if participant.NodeID == nodeID {
			isParticipant = true
			break
		}
	}
	if !isParticipant {
		return fmt.Errorf("controlserver: node %s is not a participant in operation %s", nodeID, opID)
	}
	switch phase {
	case domain.AgentTxPrepared:
		if err := o.Store.UpdateParticipantPhase(ctx, nil, opID, nodeID, domain.PhasePrepared, ""); err != nil {
			return err
		}
		if op != nil {
			lc.OnParticipantPrepared(ctx, op, nodeID)
		}
		return nil
	case domain.AgentTxCommitted:
		if err := o.Store.UpdateParticipantPhase(ctx, nil, opID, nodeID, domain.PhaseCommitted, ""); err != nil {
			return err
		}
		o.tryFinishOperation(ctx, opID)
		return nil
	case domain.AgentTxRollingBack:
		if err := o.beginRollbackFromAgent(ctx, op, nodeID, domain.PhaseRolledBack, ""); err != nil {
			return err
		}
		o.tryFinishRollback(ctx, opID)
		return nil
	case domain.AgentTxFailed:
		if err := o.beginRollbackFromAgent(ctx, op, nodeID, domain.PhaseFailed, "agent apply/rollback failed"); err != nil {
			return err
		}
		o.tryFinishRollback(ctx, opID)
		return nil
	default:
		_ = version
		return nil
	}
}

func (o *Orchestrator) beginRollbackFromAgent(ctx context.Context, op *domain.Operation, reportingNode domain.NodeID, reportingPhase domain.ParticipantPhase, errorCode string) error {
	if op == nil || op.State.IsTerminal() {
		return nil
	}
	parts, err := o.Store.ListOperationParticipants(ctx, op.ID)
	if err != nil {
		return err
	}
	return o.Store.WithTx(ctx, func(tx *sql.Tx) error {
		if err := o.Store.UpdateOperationState(ctx, tx, op.ID, domain.OpRollingBack, `{}`); err != nil {
			return err
		}
		for _, participant := range parts {
			if participant.NodeID != reportingNode && participant.Phase == domain.PhasePending {
				if err := o.Store.UpdateParticipantPhase(ctx, tx, op.ID, participant.NodeID, domain.PhaseRolledBack, ""); err != nil {
					return err
				}
			}
		}
		return o.Store.UpdateParticipantPhase(ctx, tx, op.ID, reportingNode, reportingPhase, errorCode)
	})
}

// PublishAndStart compiles, validates mixed-state prefixes, and begins a config operation.
func PublishAndStart(ctx context.Context, st *repository.Store, orch *Orchestrator, opType domain.OperationType, reqJSON string) (domain.OperationID, error) {
	oldConfigs, err := st.LoadActiveDesiredConfigs(ctx)
	if err != nil {
		return "", err
	}
	res, err := CompileAll(ctx, st)
	if err != nil {
		return "", err
	}
	nodeMap, linkMap, bundles, _, err := st.LoadCompileInput(ctx, 0)
	if err != nil {
		return "", err
	}
	var specs []compiler.NetworkSpec
	for _, b := range bundles {
		specs = append(specs, compiler.NetworkSpec{Network: b.Network, Members: b.Members, EdgeIDs: b.EdgeIDs})
	}
	participants := make([]domain.NodeID, 0, len(res.Configs))
	for id := range res.Configs {
		participants = append(participants, id)
	}
	meta := operation.ParseRequestMeta(reqJSON)
	order := operation.BuildActivationOrder(opType, meta, participants)
	switch opType {
	case domain.OpTypeCreatePhysicalLink, domain.OpTypeUpdateLinkEndpoint, domain.OpTypeDeletePhysicalLink:
		if meta.PhysicalLinkID != "" {
			link, err := st.GetPhysicalLink(ctx, domain.PhysicalLinkID(meta.PhysicalLinkID))
			if err == nil && link != nil {
				allowed := map[domain.NodeID]struct{}{
					link.InitiatorNodeID: {}, link.ListenerNodeID: {},
				}
				filtered := map[domain.NodeID]*domain.DesiredConfig{}
				for id, cfg := range res.Configs {
					if _, ok := allowed[id]; ok {
						filtered[id] = cfg
					}
				}
				res.Configs = filtered
				participants = []domain.NodeID{link.ListenerNodeID, link.InitiatorNodeID}
				order = operation.BuildActivationOrder(opType, meta, participants)
			}
		}
	}
	if err := compiler.ValidateMixedStatePrefixes(order, oldConfigs, res.Configs, linkMap, specs, nodeMap); err != nil {
		return "", err
	}
	return orch.StartConfigOperation(ctx, opType, reqJSON, res.Configs, order)
}

// RollbackOperation marks operation rolling back and signals agents (§15.4).
func (o *Orchestrator) RollbackOperation(ctx context.Context, opID domain.OperationID, reason string) error {
	body, _ := json.Marshal(map[string]string{"reason": reason})
	if err := o.Store.UpdateOperationState(ctx, nil, opID, domain.OpRollingBack, string(body)); err != nil {
		return err
	}
	parts, err := o.Store.ListOperationParticipants(ctx, opID)
	if err != nil {
		return err
	}
	for _, p := range parts {
		if p.Phase != domain.PhasePending {
			continue
		}
		// Agent never prepared; drop prepared desired pointer and finish locally.
		node, _ := o.Store.GetNode(ctx, p.NodeID)
		if node != nil {
			_ = o.Store.RevertPreparedConfig(ctx, nil, p.NodeID, node.DesiredConfigVersion)
		}
		_ = o.Store.UpdateParticipantPhase(ctx, nil, opID, p.NodeID, domain.PhaseRolledBack, "")
	}
	o.tryFinishRollback(ctx, opID)
	return nil
}
