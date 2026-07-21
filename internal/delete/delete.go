// Package delete implements node remove/uninstall sagas (T15 / §20).
// Detach Epoch commit_decided must complete before the target stops forwarding;
// parent deletion capability is removed only after the final REMOVE_EXECUTE ACK.
package delete

import (
	"errors"
	"fmt"
	"sync"
)

var (
	ErrIsControl          = errors.New("delete: cannot delete control node")
	ErrHasControlChildren = errors.New("delete: node_has_control_children")
	ErrOpenParticipant    = errors.New("delete: open epoch participant")
	ErrOperationConflict  = errors.New("delete: overlapping operation")
	ErrNotPrepared        = errors.New("delete: REMOVE_PREPARE required")
	ErrDetachNotCommitted = errors.New("delete: detach epoch not commit_decided")
	ErrCapabilityTooEarly = errors.New("delete: parent deletion capability still required")
	ErrUnknownNode        = errors.New("delete: unknown node")
	ErrBadState           = errors.New("delete: invalid state transition")
)

type NodeState string

const (
	StateActive   NodeState = "active"
	StateRemoving NodeState = "removing"
	StateDeleted  NodeState = "deleted"
)

type OutcomeCode string

const (
	OutcomeOK                  OutcomeCode = "ok"
	OutcomeUnknownLocalCleanup OutcomeCode = "unknown_local_cleanup"
)

// Node is a control-tree member tracked by the delete saga.
type Node struct {
	ID              uint64
	ParentID        uint64 // 0 = control
	IsControl       bool
	State           NodeState
	ControlChildren []uint64
	Forwarding      bool // dataplane still forwards until detach commit_decided
}

// Operation tracks an online/offline delete.
type Operation struct {
	ID                   string
	TargetID             uint64
	Phase                string // prepare | detach | execute | done
	RemovePrepared       bool
	DetachCommitDecided  bool
	ExecuteACKed         bool
	ParentCapabilityHeld bool // deletion capability on control parent
	LocalCleanupKnown    bool
	Outcome              OutcomeCode
	Offline              bool
}

// Store is an in-memory delete saga kernel for T15 gates.
type Store struct {
	mu    sync.Mutex
	nodes map[uint64]*Node
	ops   map[string]*Operation
}

func NewStore() *Store {
	return &Store{
		nodes: map[uint64]*Node{},
		ops:   map[string]*Operation{},
	}
}

func (s *Store) PutNode(n Node) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := n
	if cp.State == "" {
		cp.State = StateActive
	}
	if !cp.IsControl {
		cp.Forwarding = true
	}
	s.nodes[n.ID] = &cp
}

func (s *Store) GetNode(id uint64) (Node, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, ok := s.nodes[id]
	if !ok {
		return Node{}, ErrUnknownNode
	}
	return *n, nil
}

func (s *Store) GetOp(id string) (Operation, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	op, ok := s.ops[id]
	if !ok {
		return Operation{}, false
	}
	return *op, true
}

// Preconditions for ordinary single-node delete (§20.1).
func (s *Store) checkPreconditions(target uint64, openParticipant, otherOp bool) error {
	n, ok := s.nodes[target]
	if !ok {
		return ErrUnknownNode
	}
	if n.IsControl {
		return ErrIsControl
	}
	if len(n.ControlChildren) > 0 {
		return ErrHasControlChildren
	}
	if openParticipant {
		return ErrOpenParticipant
	}
	if otherOp {
		return ErrOperationConflict
	}
	return nil
}

// StartOnline begins REMOVE_PREPARE without stopping the dataplane (§20.2 A).
func (s *Store) StartOnline(opID string, target uint64, openParticipant, otherOp bool) (*Operation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkPreconditions(target, openParticipant, otherOp); err != nil {
		return nil, err
	}
	n := s.nodes[target]
	n.State = StateRemoving
	// Gate: must NOT stop forwarding / Agent during PREPARE.
	n.Forwarding = true
	op := &Operation{
		ID:                   opID,
		TargetID:             target,
		Phase:                "prepare",
		RemovePrepared:       true,
		ParentCapabilityHeld: true, // parent keeps deletion capability
	}
	s.ops[opID] = op
	cp := *op
	return &cp, nil
}

// DetachCommitDecided marks survivor Detach Epoch commit_decided (§20.2 B).
// After this, target is no longer required for survivor business forwarding.
func (s *Store) DetachCommitDecided(opID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	op, ok := s.ops[opID]
	if !ok {
		return ErrUnknownNode
	}
	if !op.RemovePrepared {
		return ErrNotPrepared
	}
	op.DetachCommitDecided = true
	op.Phase = "detach"
	n := s.nodes[op.TargetID]
	// Business traffic no longer needs the target; control parent still holds capability.
	n.Forwarding = false
	return nil
}

// DropParentCapabilityTooEarly is rejected until EXECUTE ACK (§20.2 C / gate).
func (s *Store) DropParentCapability(opID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	op, ok := s.ops[opID]
	if !ok {
		return ErrUnknownNode
	}
	if !op.ExecuteACKed {
		return ErrCapabilityTooEarly
	}
	op.ParentCapabilityHeld = false
	return nil
}

// Execute sends REMOVE_EXECUTE after detach commit_decided; ACK enables local uninstall.
func (s *Store) Execute(opID string, ackReceived bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	op, ok := s.ops[opID]
	if !ok {
		return ErrUnknownNode
	}
	if !op.DetachCommitDecided {
		return ErrDetachNotCommitted
	}
	op.Phase = "execute"
	if ackReceived {
		op.ExecuteACKed = true
		op.LocalCleanupKnown = true
		op.Outcome = OutcomeOK
		n := s.nodes[op.TargetID]
		n.State = StateDeleted
		n.Forwarding = false
		op.Phase = "done"
	}
	return nil
}

// FinalizeParentAfterACK drops deletion capability only after last EXECUTE ACK.
func (s *Store) FinalizeParentAfterACK(opID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	op, ok := s.ops[opID]
	if !ok {
		return ErrUnknownNode
	}
	if !op.ExecuteACKed {
		return ErrCapabilityTooEarly
	}
	op.ParentCapabilityHeld = false
	op.Phase = "done"
	return nil
}

// OfflineDelete runs survivor detach without local cleanup certainty (§20.4).
func (s *Store) OfflineDelete(opID string, target uint64, openParticipant, otherOp bool) (*Operation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkPreconditions(target, openParticipant, otherOp); err != nil {
		return nil, err
	}
	n := s.nodes[target]
	n.State = StateRemoving
	op := &Operation{
		ID:                   opID,
		TargetID:             target,
		Phase:                "detach",
		RemovePrepared:       true,
		DetachCommitDecided:  true,
		Offline:              true,
		LocalCleanupKnown:    false,
		Outcome:              OutcomeUnknownLocalCleanup,
		ParentCapabilityHeld: false, // no live control path to target
	}
	n.State = StateDeleted
	n.Forwarding = false
	op.Phase = "done"
	s.ops[opID] = op
	cp := *op
	return &cp, nil
}

// AssertTransitKeepsForwardingUntilDetach documents the mid-delete gate.
func (s *Store) AssertTransitKeepsForwardingUntilDetach(opID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	op, ok := s.ops[opID]
	if !ok {
		return ErrUnknownNode
	}
	n := s.nodes[op.TargetID]
	if op.DetachCommitDecided {
		if n.Forwarding {
			return fmt.Errorf("delete: target still forwarding after commit_decided")
		}
		return nil
	}
	if !n.Forwarding {
		return fmt.Errorf("delete: transit node stopped before detach commit_decided")
	}
	return nil
}
