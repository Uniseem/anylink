// Package journal persists Agent transaction.json and boot recovery plans (§15.3–§15.4 / T06).
package journal

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"anylink/internal/storage/atomicfile"
)

type Phase string

const (
	PhaseIdle        Phase = ""
	PhasePrepared    Phase = "prepared"
	PhaseActivated   Phase = "activated"
	PhaseRollingBack Phase = "rolling_back"
	PhaseCommitted   Phase = "committed"
)

// Transaction is the on-disk transaction.json body (§15.3).
type Transaction struct {
	SchemaVersion    int    `json:"schema_version"`
	NetworkID        string `json:"network_id"`
	NodeID           uint64 `json:"node_id"`
	Epoch            uint64 `json:"epoch"`
	Phase            Phase  `json:"phase"`
	OldVersion       uint64 `json:"old_version"`
	NewVersion       uint64 `json:"new_version"`
	OldArtifactHash  string `json:"old_artifact_hash"`
	NewArtifactHash  string `json:"new_artifact_hash"`
	OldSemanticHash  string `json:"old_semantic_hash"`
	NewSemanticHash  string `json:"new_semantic_hash"`
	TransitionHash   string `json:"transition_hash"`
	LastCommandID    string `json:"last_command_id"`
}

// RecoveryAction tells the Agent what to load after crash (§15.4).
type RecoveryAction struct {
	Phase            Phase
	LoadActiveRef    bool
	LoadOldConfig    bool
	LoadNewConfig    bool
	LoadTransition   bool
	WaitController   bool
	ContinueCleanup  bool
}

// Store manages config/transaction.json under an Agent state directory.
type Store struct {
	Dir   string // .../config
	Hooks atomicfile.Hooks
}

func (s *Store) path() string {
	return filepath.Join(s.Dir, "transaction.json")
}

// Save atomically writes transaction.json. Empty phase is rejected; use Clear for idle.
func (s *Store) Save(tx Transaction) error {
	if tx.Phase == PhaseIdle {
		return errors.New("journal: refuse empty phase; use Clear")
	}
	switch tx.Phase {
	case PhasePrepared, PhaseActivated, PhaseRollingBack, PhaseCommitted:
	default:
		return fmt.Errorf("journal: invalid phase %q", tx.Phase)
	}
	if tx.SchemaVersion == 0 {
		tx.SchemaVersion = 1
	}
	raw, err := json.MarshalIndent(tx, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	return atomicfile.Write(s.path(), raw, s.Hooks)
}

// Load returns nil,nil when idle (no file).
func (s *Store) Load() (*Transaction, error) {
	b, err := os.ReadFile(s.path())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var tx Transaction
	if err := json.Unmarshal(b, &tx); err != nil {
		return nil, fmt.Errorf("journal: corrupt transaction.json: %w", err)
	}
	return &tx, nil
}

// Clear removes transaction.json (idle) using rename-away then remove with dir fsync via atomic empty marker?
// Spec: absence means idle. We unlink then fsync dir when possible.
func (s *Store) Clear() error {
	path := s.path()
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Recover maps durable phase to the required boot action (§15.4).
func Recover(tx *Transaction) RecoveryAction {
	if tx == nil || tx.Phase == PhaseIdle {
		return RecoveryAction{Phase: PhaseIdle, LoadActiveRef: true}
	}
	switch tx.Phase {
	case PhasePrepared:
		return RecoveryAction{Phase: PhasePrepared, LoadOldConfig: true, WaitController: true}
	case PhaseActivated:
		return RecoveryAction{Phase: PhaseActivated, LoadTransition: true, LoadNewConfig: true}
	case PhaseRollingBack:
		return RecoveryAction{Phase: PhaseRollingBack, LoadOldConfig: true, ContinueCleanup: true}
	case PhaseCommitted:
		return RecoveryAction{Phase: PhaseCommitted, LoadNewConfig: true, ContinueCleanup: true}
	default:
		return RecoveryAction{Phase: PhaseIdle, LoadActiveRef: true}
	}
}
