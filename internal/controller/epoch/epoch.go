// Package epoch implements the controller Epoch state machine (T10 / §14).
package epoch

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

type State string

const (
	StatePreparing     State = "preparing"
	StatePrepared      State = "prepared"
	StateActivating    State = "activating"
	StateRollingBack   State = "rolling_back"
	StateAborted       State = "aborted"
	StateCommitDecided State = "commit_decided"
	StateFinalizing    State = "finalizing"
	StateFinalized     State = "finalized"
)

type ParticipantState string

const (
	PartPending     ParticipantState = "pending"
	PartPrepared    ParticipantState = "prepared"
	PartActivated   ParticipantState = "activated"
	PartRollingBack ParticipantState = "rolling_back"
	PartRolledBack  ParticipantState = "rolled_back"
	PartFinalized   ParticipantState = "finalized"
)

type Participant struct {
	NodeID modelNode
	State  ParticipantState
}

type modelNode = uint64

// Engine is an in-memory durable epoch driver for fault-injection tests.
// Persistence hooks simulate fsync points without a full controller DB write path.
type Engine struct {
	mu sync.Mutex

	Epoch            uint64
	State            State
	ActivationOrder  []modelNode
	RollbackOrder    []modelNode
	CurrentIndex     int
	Participants     map[modelNode]*Participant

	// InjectFailAfter names the step that should fail once: prepare_fsync, activate_journal, etc.
	InjectFailAfter string
	failUsed        bool
}

func New(epoch uint64, order []modelNode) *Engine {
	p := map[modelNode]*Participant{}
	for _, id := range order {
		p[id] = &Participant{NodeID: id, State: PartPending}
	}
	return &Engine{
		Epoch: epoch, State: StatePreparing,
		ActivationOrder: append([]modelNode(nil), order...),
		Participants:    p,
	}
}

func (e *Engine) maybeFail(step string) error {
	if e.InjectFailAfter == step && !e.failUsed {
		e.failUsed = true
		return fmt.Errorf("epoch: injected fault at %s", step)
	}
	return nil
}

// OnPrepared records a node PREPARED ack.
func (e *Engine) OnPrepared(node modelNode) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	p, ok := e.Participants[node]
	if !ok {
		return errors.New("unknown participant")
	}
	p.State = PartPrepared
	for _, id := range e.ActivationOrder {
		if e.Participants[id].State != PartPrepared {
			return nil
		}
	}
	e.State = StatePrepared
	return nil
}

// BeginActivate moves to activating after all prepared.
func (e *Engine) BeginActivate() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.State != StatePrepared {
		return fmt.Errorf("epoch: begin activate from %s", e.State)
	}
	e.State = StateActivating
	e.CurrentIndex = 0
	return nil
}

// NextActivateTarget returns the next node to ACTIVATE, or 0 if done.
func (e *Engine) NextActivateTarget() (modelNode, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.State != StateActivating {
		return 0, false
	}
	if e.CurrentIndex >= len(e.ActivationOrder) {
		return 0, false
	}
	return e.ActivationOrder[e.CurrentIndex], true
}

// OnActivated advances only after durable ACTIVATED for the current head (§14.7 serial).
func (e *Engine) OnActivated(node modelNode) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.State != StateActivating {
		return fmt.Errorf("epoch: not activating")
	}
	if e.CurrentIndex >= len(e.ActivationOrder) || e.ActivationOrder[e.CurrentIndex] != node {
		return fmt.Errorf("epoch: activated out of order: got %d want index %d", node, e.CurrentIndex)
	}
	if err := e.maybeFail("activate_ack"); err != nil {
		return err
	}
	e.Participants[node].State = PartActivated
	e.CurrentIndex++
	return nil
}

// CommitDecided requires all participants activated (§14.8).
func (e *Engine) CommitDecided() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.State != StateActivating {
		return fmt.Errorf("epoch: commit from %s", e.State)
	}
	for _, id := range e.ActivationOrder {
		if e.Participants[id].State != PartActivated {
			return errors.New("epoch: not all activated")
		}
	}
	if err := e.maybeFail("commit_decided"); err != nil {
		return err
	}
	e.State = StateCommitDecided
	return nil
}

// StartRollback builds rollback_order = reverse(activated prefix) (§14.9).
func (e *Engine) StartRollback() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.State == StateCommitDecided || e.State == StateFinalized {
		return errors.New("epoch: cannot rollback after commit_decided")
	}
	var activated []modelNode
	for _, id := range e.ActivationOrder {
		if e.Participants[id].State == PartActivated {
			activated = append(activated, id)
		} else {
			break // must be a prefix
		}
	}
	// Verify prefix property for any later activated (corruption).
	seenNon := false
	for _, id := range e.ActivationOrder {
		st := e.Participants[id].State
		if st == PartActivated {
			if seenNon {
				return errors.New("epoch: activated set not a prefix; isolate")
			}
		} else {
			seenNon = true
		}
	}
	e.RollbackOrder = reverse(activated)
	e.CurrentIndex = 0
	e.State = StateRollingBack
	return nil
}

func reverse(in []modelNode) []modelNode {
	out := make([]modelNode, len(in))
	for i := range in {
		out[i] = in[len(in)-1-i]
	}
	return out
}

func (e *Engine) NextRollbackTarget() (modelNode, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.State != StateRollingBack || e.CurrentIndex >= len(e.RollbackOrder) {
		return 0, false
	}
	return e.RollbackOrder[e.CurrentIndex], true
}

func (e *Engine) OnRolledBack(node modelNode) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.State != StateRollingBack {
		return errors.New("epoch: not rolling back")
	}
	if e.RollbackOrder[e.CurrentIndex] != node {
		return errors.New("epoch: rollback out of order")
	}
	e.Participants[node].State = PartRolledBack
	e.CurrentIndex++
	if e.CurrentIndex >= len(e.RollbackOrder) {
		e.State = StateAborted
	}
	return nil
}

func (e *Engine) Finalize() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.State != StateCommitDecided {
		return fmt.Errorf("epoch: finalize from %s", e.State)
	}
	e.State = StateFinalizing
	for _, id := range e.ActivationOrder {
		e.Participants[id].State = PartFinalized
	}
	e.State = StateFinalized
	return nil
}

// SnapshotJSON is used to simulate controller restart recovery.
func (e *Engine) SnapshotJSON() ([]byte, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	type wire struct {
		Epoch           uint64
		State           State
		ActivationOrder []modelNode
		RollbackOrder   []modelNode
		CurrentIndex    int
		Participants    map[modelNode]ParticipantState
	}
	w := wire{
		Epoch: e.Epoch, State: e.State, ActivationOrder: e.ActivationOrder,
		RollbackOrder: e.RollbackOrder, CurrentIndex: e.CurrentIndex,
		Participants: map[modelNode]ParticipantState{},
	}
	for id, p := range e.Participants {
		w.Participants[id] = p.State
	}
	return json.Marshal(w)
}

func Restore(raw []byte) (*Engine, error) {
	type wire struct {
		Epoch           uint64
		State           State
		ActivationOrder []modelNode
		RollbackOrder   []modelNode
		CurrentIndex    int
		Participants    map[modelNode]ParticipantState
	}
	var w wire
	if err := json.Unmarshal(raw, &w); err != nil {
		return nil, err
	}
	e := New(w.Epoch, w.ActivationOrder)
	e.State = w.State
	e.RollbackOrder = w.RollbackOrder
	e.CurrentIndex = w.CurrentIndex
	for id, st := range w.Participants {
		e.Participants[id] = &Participant{NodeID: id, State: st}
	}
	return e, nil
}
