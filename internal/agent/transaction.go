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
	var pub ed25519.PublicKey
	var pubErr error
	if cmd.Action == domain.ConfigCmdApply || cmd.Action == domain.ConfigCmdPrepare || cmd.Action == domain.ConfigCmdRollback {
		pub, pubErr = loadCommandPubkey(r.Root)
	}
	var err error
	switch cmd.Action {
	case domain.ConfigCmdApply:
		if pubErr != nil {
			err = fmt.Errorf("agent: load controller command public key: %w", pubErr)
		} else {
			err = r.applyImmediate(cmd, pub)
		}
	case domain.ConfigCmdPrepare:
		if pubErr != nil {
			err = fmt.Errorf("agent: load controller command public key: %w", pubErr)
		} else {
			err = r.prepare(cmd, pub)
		}
	case domain.ConfigCmdActivate:
		err = r.activate(cmd)
	case domain.ConfigCmdCommit:
		err = r.commit(cmd)
	case domain.ConfigCmdRollback:
		if pubErr != nil {
			err = fmt.Errorf("agent: load controller command public key: %w", pubErr)
		} else {
			err = r.rollback(cmd, pub)
		}
	default:
		return fmt.Errorf("agent: unknown config command %q", cmd.Action)
	}
	if err != nil && cmd.OperationID != "" {
		r.recordCommandFailure(cmd)
	}
	return err
}

func (r *TransactionRunner) recordCommandFailure(cmd *domain.ConfigCommand) {
	tx, _ := r.Store.LoadTransaction()
	if tx != nil && (tx.Phase == "failed" || tx.Phase == "rolling_back" || tx.Phase == "rolled_back") {
		return
	}
	previous, _ := r.Store.ActiveVersion()
	failed := &Transaction{
		Phase: "failed", Version: cmd.ConfigVersion, PreviousVersion: previous, OperationID: string(cmd.OperationID),
	}
	if tx != nil {
		failed.Version = tx.Version
		failed.PreviousVersion = tx.PreviousVersion
		if tx.OperationID != "" {
			failed.OperationID = tx.OperationID
		}
	}
	_ = r.Store.SaveTransaction(failed)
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
	if err := PersistControllerEndpointsFromConfig(r.Root, raw); err != nil {
		return err
	}
	return r.Store.PromoteActive(cmd.ConfigVersion)
}

func (r *TransactionRunner) prepare(cmd *domain.ConfigCommand, pub ed25519.PublicKey) error {
	raw := []byte(cmd.DesiredConfig)
	if err := VerifyDesiredConfig(raw, cmd.ConfigHash, cmd.Signature, pub); err != nil {
		return err
	}
	previous, _ := r.Store.ActiveVersion()
	tx := &Transaction{
		Phase: "preparing", Version: cmd.ConfigVersion, PreviousVersion: previous, OperationID: string(cmd.OperationID),
	}
	if err := r.Store.SaveTransaction(tx); err != nil {
		return err
	}
	if err := r.Store.StageVersion(cmd.ConfigVersion, raw); err != nil {
		_ = r.Store.ClearTransaction()
		return err
	}
	if err := r.Applier.ApplyDesired(raw, r.Root); err != nil {
		if rollbackErr := r.restoreAfterPrepareFailure(tx); rollbackErr != nil {
			return fmt.Errorf("%w; local rollback failed: %v", err, rollbackErr)
		}
		return err
	}
	if err := PersistControllerEndpointsFromConfig(r.Root, raw); err != nil {
		if rollbackErr := r.restoreAfterPrepareFailure(tx); rollbackErr != nil {
			return fmt.Errorf("%w; local rollback failed: %v", err, rollbackErr)
		}
		return err
	}
	return r.Store.SaveTransaction(&Transaction{
		Phase: "prepared", Version: cmd.ConfigVersion, PreviousVersion: previous, OperationID: string(cmd.OperationID),
	})
}

func (r *TransactionRunner) restoreAfterPrepareFailure(tx *Transaction) error {
	if tx == nil {
		return fmt.Errorf("agent: missing transaction")
	}
	failed := func(err error) error {
		_ = r.Store.SaveTransaction(&Transaction{
			Phase: "failed", Version: tx.Version, PreviousVersion: tx.PreviousVersion, OperationID: tx.OperationID,
		})
		return err
	}
	if tx.PreviousVersion <= 0 {
		return failed(fmt.Errorf("agent: no previous config available"))
	}
	if err := r.Store.SaveTransaction(&Transaction{
		Phase: "rolling_back", Version: tx.Version, PreviousVersion: tx.PreviousVersion, OperationID: tx.OperationID,
	}); err != nil {
		return err
	}
	raw, err := r.Store.LoadVersion(tx.PreviousVersion)
	if err != nil {
		return failed(err)
	}
	if err := r.Applier.ApplyDesired(raw, r.Root); err != nil {
		return failed(err)
	}
	if err := PersistControllerEndpointsFromConfig(r.Root, raw); err != nil {
		return failed(err)
	}
	return r.Store.SaveTransaction(&Transaction{
		Phase: "rolled_back", Version: tx.PreviousVersion, PreviousVersion: tx.PreviousVersion, OperationID: tx.OperationID,
	})
}

func (r *TransactionRunner) activate(cmd *domain.ConfigCommand) error {
	tx, err := r.Store.LoadTransaction()
	if err != nil || tx == nil {
		return fmt.Errorf("agent: no transaction for activate")
	}
	if cmd != nil && cmd.OperationID != "" && tx.OperationID != "" && string(cmd.OperationID) != tx.OperationID {
		return fmt.Errorf("agent: activate operation mismatch")
	}
	if cmd != nil && cmd.ConfigVersion > 0 && cmd.ConfigVersion != tx.Version {
		return fmt.Errorf("agent: activate config version mismatch")
	}
	prev := tx.PreviousVersion
	if prev <= 0 {
		prev, _ = r.Store.ActiveVersion()
	}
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

func (r *TransactionRunner) rollback(cmd *domain.ConfigCommand, pub ed25519.PublicKey) error {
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
		err := fmt.Errorf("agent: rollback missing previous config version %d", prev)
		_ = r.Store.SaveTransaction(&Transaction{Phase: "failed", Version: prev, PreviousVersion: prev, OperationID: transactionOperationID(tx)})
		return err
	}
	if err := VerifyDesiredConfig(raw, cmd.ConfigHash, cmd.Signature, pub); err != nil {
		return err
	}
	if err := r.Applier.ApplyDesired(raw, r.Root); err != nil {
		_ = r.Store.SaveTransaction(&Transaction{Phase: "failed", Version: prev, PreviousVersion: prev, OperationID: transactionOperationID(tx)})
		return err
	}
	if err := PersistControllerEndpointsFromConfig(r.Root, raw); err != nil {
		_ = r.Store.SaveTransaction(&Transaction{Phase: "failed", Version: prev, PreviousVersion: prev, OperationID: transactionOperationID(tx)})
		return err
	}
	if prev > 0 {
		if err := r.Store.PromoteActive(prev); err != nil {
			_ = r.Store.SaveTransaction(&Transaction{Phase: "failed", Version: prev, PreviousVersion: prev, OperationID: transactionOperationID(tx)})
			return err
		}
	}
	opID := ""
	if tx != nil {
		opID = tx.OperationID
	}
	return r.Store.SaveTransaction(&Transaction{Phase: "rolled_back", Version: prev, OperationID: opID})
}

func transactionOperationID(tx *Transaction) string {
	if tx == nil {
		return ""
	}
	return tx.OperationID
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
	case "failed":
		return domain.AgentTxFailed, tx.Version, domain.OperationID(tx.OperationID)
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
			if rollbackErr := r.restoreAfterPrepareFailure(tx); rollbackErr != nil {
				return fmt.Errorf("%w; local rollback failed: %v", err, rollbackErr)
			}
			return nil
		}
		if _, err := domain.ParseDesiredConfig(raw); err != nil {
			if rollbackErr := r.restoreAfterPrepareFailure(tx); rollbackErr != nil {
				return fmt.Errorf("%w; local rollback failed: %v", err, rollbackErr)
			}
			return nil
		}
		if err := r.Applier.ApplyDesired(raw, r.Root); err != nil {
			if rollbackErr := r.restoreAfterPrepareFailure(tx); rollbackErr != nil {
				return fmt.Errorf("%w; local rollback failed: %v", err, rollbackErr)
			}
			return nil
		}
		if err := PersistControllerEndpointsFromConfig(r.Root, raw); err != nil {
			if rollbackErr := r.restoreAfterPrepareFailure(tx); rollbackErr != nil {
				return fmt.Errorf("%w; local rollback failed: %v", err, rollbackErr)
			}
			return nil
		}
		return r.Store.SaveTransaction(&Transaction{
			Phase: "prepared", Version: tx.Version, PreviousVersion: tx.PreviousVersion, OperationID: tx.OperationID,
		})
	case "activating":
		if err := r.Store.PromoteActive(tx.Version); err != nil {
			return err
		}
		return r.Store.SaveTransaction(&Transaction{
			Phase: "activated", Version: tx.Version, PreviousVersion: tx.PreviousVersion, OperationID: tx.OperationID,
		})
	case "rolling_back":
		return r.restoreAfterPrepareFailure(tx)
	default:
		return nil
	}
}
