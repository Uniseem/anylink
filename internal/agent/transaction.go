package agent

import (
	"crypto/ed25519"
	"fmt"

	"github.com/FengYuchen1314/anylink/internal/domain"
)

// TransactionRunner executes PREPARE/ACTIVATE/COMMIT/ROLLBACK on the agent (§15).
type TransactionRunner struct {
	Store   *ConfigStore
	Applier *ConfigApplier
	Root    string
}

// HandleCommand applies a controller config command.
func (r *TransactionRunner) HandleCommand(cmd *domain.ConfigCommand) error {
	if r == nil || cmd == nil || cmd.Action == domain.ConfigCmdNone {
		return nil
	}
	pub, _ := loadCommandPubkey(r.Root)
	switch cmd.Action {
	case domain.ConfigCmdApply:
		return r.applyImmediate(cmd, pub)
	case domain.ConfigCmdPrepare:
		return r.prepare(cmd, pub)
	case domain.ConfigCmdActivate:
		return r.activate(cmd)
	case domain.ConfigCmdCommit:
		return r.commit(cmd)
	case domain.ConfigCmdRollback:
		return r.rollback(cmd)
	default:
		return fmt.Errorf("agent: unknown config command %q", cmd.Action)
	}
}

func (r *TransactionRunner) applyImmediate(cmd *domain.ConfigCommand, pub ed25519.PublicKey) error {
	raw := []byte(cmd.DesiredConfig)
	if err := VerifyDesiredConfig(raw, cmd.ConfigHash, cmd.Signature, pub); err != nil {
		return err
	}
	if err := r.Store.StageVersion(cmd.ConfigVersion, raw); err != nil {
		return err
	}
	if err := r.Applier.ApplyDesired(raw, r.Root); err != nil {
		return err
	}
	_ = PersistControllerEndpointsFromConfig(r.Root, raw)
	return r.Store.PromoteActive(cmd.ConfigVersion)
}

func (r *TransactionRunner) prepare(cmd *domain.ConfigCommand, pub ed25519.PublicKey) error {
	raw := []byte(cmd.DesiredConfig)
	if err := VerifyDesiredConfig(raw, cmd.ConfigHash, cmd.Signature, pub); err != nil {
		return err
	}
	if err := r.Store.SaveTransaction(&Transaction{
		Phase: "preparing", Version: cmd.ConfigVersion, OperationID: string(cmd.OperationID),
	}); err != nil {
		return err
	}
	if err := r.Store.StageVersion(cmd.ConfigVersion, raw); err != nil {
		return err
	}
	if err := r.Applier.ApplyDesired(raw, r.Root); err != nil {
		_ = r.Store.ClearTransaction()
		return err
	}
	_ = PersistControllerEndpointsFromConfig(r.Root, raw)
	return r.Store.SaveTransaction(&Transaction{
		Phase: "prepared", Version: cmd.ConfigVersion, OperationID: string(cmd.OperationID),
	})
}

func (r *TransactionRunner) activate(cmd *domain.ConfigCommand) error {
	tx, err := r.Store.LoadTransaction()
	if err != nil || tx == nil {
		return fmt.Errorf("agent: no transaction for activate")
	}
	_ = cmd
	prev, _ := r.Store.ActiveVersion()
	if err := r.Store.SaveTransaction(&Transaction{
		Phase: "activating", Version: tx.Version, PreviousVersion: prev, OperationID: tx.OperationID,
	}); err != nil {
		return err
	}
	if err := r.Store.PromoteActive(tx.Version); err != nil {
		return err
	}
	// Stay in "activated" until controller sends COMMIT; do not pretend the tx is closed.
	return r.Store.SaveTransaction(&Transaction{
		Phase: "activated", Version: tx.Version, PreviousVersion: prev, OperationID: tx.OperationID,
	})
}

func (r *TransactionRunner) commit(cmd *domain.ConfigCommand) error {
	_ = cmd
	return r.Store.ClearTransaction()
}

func (r *TransactionRunner) rollback(cmd *domain.ConfigCommand) error {
	tx, err := r.Store.LoadTransaction()
	if err != nil {
		return err
	}
	prev := int64(0)
	if tx != nil && tx.PreviousVersion > 0 {
		prev = tx.PreviousVersion
	} else if cmd != nil && cmd.ConfigVersion > 0 {
		prev = cmd.ConfigVersion
	}
	var raw []byte
	if prev > 0 {
		raw, _ = r.Store.LoadVersion(prev)
	}
	if len(raw) == 0 && cmd != nil && len(cmd.DesiredConfig) > 0 {
		raw = []byte(cmd.DesiredConfig)
		if prev == 0 {
			prev = cmd.ConfigVersion
		}
	}
	if len(raw) == 0 {
		return fmt.Errorf("agent: rollback missing previous config version %d", prev)
	}
	if err := r.Applier.ApplyDesired(raw, r.Root); err != nil {
		return err
	}
	if prev > 0 {
		if err := r.Store.PromoteActive(prev); err != nil {
			return err
		}
	}
	opID := ""
	if tx != nil {
		opID = tx.OperationID
	}
	return r.Store.SaveTransaction(&Transaction{Phase: "rolled_back", Version: prev, OperationID: opID})
}

// CurrentPhase maps local transaction.json to controller heartbeat phase.
func (r *TransactionRunner) CurrentPhase() (domain.AgentTransactionPhase, int64, domain.OperationID) {
	tx, err := r.Store.LoadTransaction()
	if err != nil || tx == nil {
		return domain.AgentTxNone, 0, ""
	}
	switch tx.Phase {
	case "preparing":
		return domain.AgentTxPreparing, tx.Version, domain.OperationID(tx.OperationID)
	case "prepared":
		return domain.AgentTxPrepared, tx.Version, domain.OperationID(tx.OperationID)
	case "activating":
		return domain.AgentTxActivating, tx.Version, domain.OperationID(tx.OperationID)
	case "activated", "committed":
		// "activated" means promote succeeded; report committed so controller can COMMIT.
		return domain.AgentTxCommitted, tx.Version, domain.OperationID(tx.OperationID)
	case "rolling_back", "rolled_back":
		return domain.AgentTxRollingBack, tx.Version, domain.OperationID(tx.OperationID)
	default:
		return domain.AgentTxNone, tx.Version, domain.OperationID(tx.OperationID)
	}
}

// Recover resumes an incomplete transaction after crash (§16.2).
func (r *TransactionRunner) Recover() error {
	tx, err := r.Store.LoadTransaction()
	if err != nil || tx == nil {
		return nil
	}
	switch tx.Phase {
	case "preparing":
		raw, err := r.Store.LoadVersion(tx.Version)
		if err != nil {
			return r.Store.ClearTransaction()
		}
		if _, err := domain.ParseDesiredConfig(raw); err != nil {
			return r.Store.ClearTransaction()
		}
		if err := r.Applier.ApplyDesired(raw, r.Root); err != nil {
			_ = r.Store.ClearTransaction()
			return err
		}
		return r.Store.SaveTransaction(&Transaction{Phase: "prepared", Version: tx.Version, OperationID: tx.OperationID})
	case "activating":
		if err := r.Store.PromoteActive(tx.Version); err != nil {
			return err
		}
		return r.Store.SaveTransaction(&Transaction{
			Phase: "activated", Version: tx.Version, PreviousVersion: tx.PreviousVersion, OperationID: tx.OperationID,
		})
	default:
		return nil
	}
}
