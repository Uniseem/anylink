package controlserver

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/security/sign"
	"github.com/FengYuchen1314/anylink/internal/storage/repository"
)

// Orchestrator drives PREPARE/ACTIVATE/COMMIT across operation participants (T11).
type Orchestrator struct {
	Store   *repository.Store
	SignKey ed25519.PrivateKey
}

func (o *Orchestrator) signConfig(raw []byte) string {
	if len(o.SignKey) == 0 {
		return ""
	}
	return hex.EncodeToString(sign.Sign(o.SignKey, raw))
}

// StartConfigOperation stores prepared configs and opens an operation.
func (o *Orchestrator) StartConfigOperation(ctx context.Context, opType domain.OperationType, reqJSON string, configs map[domain.NodeID]*domain.DesiredConfig) (domain.OperationID, error) {
	opID := domain.OperationID("op-" + uuid.NewString())
	now := time.Now().UTC()
	if err := o.Store.PublishPreparedConfigs(ctx, configs); err != nil {
		return "", err
	}
	return opID, o.Store.WithTx(ctx, func(tx *sql.Tx) error {
		if err := o.Store.InsertOperation(ctx, tx, domain.Operation{
			ID: opID, Type: opType, State: domain.OpPreparing,
			RequestJSON: reqJSON, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			return err
		}
		for nodeID := range configs {
			if err := o.Store.InsertOperationParticipant(ctx, tx, domain.OperationParticipant{
				OperationID: opID, NodeID: nodeID, Phase: domain.PhasePending, UpdatedAt: now,
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

// HeartbeatCommand decides the next config command for a node.
func (o *Orchestrator) HeartbeatCommand(ctx context.Context, nodeID domain.NodeID, applied int64, txPhase domain.AgentTransactionPhase, txVersion int64, opID domain.OperationID) (*domain.ConfigCommand, error) {
	op, part, err := o.Store.GetOpenParticipantForNode(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	if op != nil && part != nil {
		return o.commandForOperation(ctx, nodeID, applied, txPhase, txVersion, op, part)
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
	switch part.Phase {
	case domain.PhasePending:
		cmd.Action = domain.ConfigCmdPrepare
	case domain.PhasePrepared:
		if o.allPrepared(ctx, op.ID) || o.canActivateNow(ctx, op, nodeID) {
			cmd.Action = domain.ConfigCmdActivate
			_ = o.Store.UpdateParticipantPhase(ctx, nil, op.ID, nodeID, domain.PhaseActivating, "")
		} else {
			cmd.Action = domain.ConfigCmdNone
		}
	case domain.PhaseActivating:
		if txPhase == domain.AgentTxCommitted {
			cmd.Action = domain.ConfigCmdCommit
		} else {
			cmd.Action = domain.ConfigCmdActivate
		}
	default:
		cmd.Action = domain.ConfigCmdNone
	}
	if cmd.Action != domain.ConfigCmdNone {
		o.tryFinishOperation(ctx, op.ID)
	}
	return cmd, nil
}

func (o *Orchestrator) allPrepared(ctx context.Context, opID domain.OperationID) bool {
	parts, err := o.Store.ListOperationParticipants(ctx, opID)
	if err != nil {
		return false
	}
	for _, p := range parts {
		if p.Phase == domain.PhasePending {
			return false
		}
	}
	return len(parts) > 0
}

func (o *Orchestrator) canActivateNow(ctx context.Context, op *domain.Operation, nodeID domain.NodeID) bool {
	parts, err := o.Store.ListOperationParticipants(ctx, op.ID)
	if err != nil {
		return false
	}
	for _, p := range parts {
		if p.Phase != domain.PhasePrepared && p.Phase != domain.PhaseCommitted && p.Phase != domain.PhaseActivating {
			return false
		}
	}
	_ = nodeID
	return true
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
	now := time.Now().UTC()
	_ = o.Store.WithTx(ctx, func(tx *sql.Tx) error {
		for _, p := range parts {
			node, _ := o.Store.GetNode(ctx, p.NodeID)
			if node == nil {
				continue
			}
			if err := o.Store.PromoteNodeConfigState(ctx, tx, p.NodeID, node.DesiredConfigVersion); err != nil {
				return err
			}
		}
		return o.Store.UpdateOperationState(ctx, tx, opID, domain.OpSucceeded, `{}`)
	})
	_ = now
}

// HandleAgentPhase updates participant tracking from heartbeat reports.
func (o *Orchestrator) HandleAgentPhase(ctx context.Context, nodeID domain.NodeID, phase domain.AgentTransactionPhase, version int64, opID domain.OperationID) error {
	if phase == domain.AgentTxNone || opID == "" {
		return nil
	}
	switch phase {
	case domain.AgentTxPrepared:
		return o.Store.UpdateParticipantPhase(ctx, nil, opID, nodeID, domain.PhasePrepared, "")
	case domain.AgentTxCommitted:
		return o.Store.UpdateParticipantPhase(ctx, nil, opID, nodeID, domain.PhaseCommitted, "")
	case domain.AgentTxRollingBack:
		return o.Store.UpdateParticipantPhase(ctx, nil, opID, nodeID, domain.PhaseRollingBack, "")
	default:
		_ = version
		return nil
	}
}

// PublishAndStart compiles and begins a config operation.
func PublishAndStart(ctx context.Context, st *repository.Store, orch *Orchestrator, opType domain.OperationType, reqJSON string) (domain.OperationID, error) {
	res, err := CompileAll(ctx, st)
	if err != nil {
		return "", err
	}
	return orch.StartConfigOperation(ctx, opType, reqJSON, res.Configs)
}

// RollbackOperation marks operation failed and signals rollback to agents.
func (o *Orchestrator) RollbackOperation(ctx context.Context, opID domain.OperationID, reason string) error {
	body, _ := json.Marshal(map[string]string{"reason": reason})
	return o.Store.UpdateOperationState(ctx, nil, opID, domain.OpRollingBack, string(body))
}
