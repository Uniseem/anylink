package domain

import (
	"fmt"
	"time"
)

// OperationState follows configuration transaction lifecycle (§15).
type OperationState string

const (
	OpPlanning      OperationState = "planning"
	OpPreparing     OperationState = "preparing"
	OpPrepared      OperationState = "prepared"
	OpActivating    OperationState = "activating"
	OpVerifying     OperationState = "verifying"
	OpCommitDecided OperationState = "commit_decided"
	OpFinalizing    OperationState = "finalizing"
	OpSucceeded     OperationState = "succeeded"
	OpRollingBack   OperationState = "rolling_back"
	OpRolledBack    OperationState = "rolled_back"
	OpFailed        OperationState = "failed"
)

var allOperationStates = []OperationState{
	OpPlanning, OpPreparing, OpPrepared, OpActivating, OpVerifying,
	OpCommitDecided, OpFinalizing, OpSucceeded, OpRollingBack, OpRolledBack, OpFailed,
}

func ParseOperationState(s string) (OperationState, error) {
	st := OperationState(s)
	for _, v := range allOperationStates {
		if st == v {
			return st, nil
		}
	}
	return "", fmt.Errorf("domain: unknown operation state %q", s)
}

func (s OperationState) Valid() bool {
	_, err := ParseOperationState(string(s))
	return err == nil
}

func (s OperationState) IsTerminal() bool {
	return s == OpSucceeded || s == OpRolledBack || s == OpFailed
}

// OperationType identifies the mutation kind.
type OperationType string

const (
	OpTypeCreatePhysicalLink  OperationType = "create_physical_link"
	OpTypeUpdateLinkEndpoint  OperationType = "update_link_endpoint"
	OpTypeDeletePhysicalLink  OperationType = "delete_physical_link"
	OpTypeActivateLogicalNet  OperationType = "activate_logical_network"
	OpTypeAddLeaf             OperationType = "add_leaf"
	OpTypeRemoveLeaf          OperationType = "remove_leaf"
	OpTypeDeleteLogicalNet    OperationType = "delete_logical_network"
	OpTypePromoteControllerEP OperationType = "promote_controller_endpoint"
	OpTypeRetireControllerEP  OperationType = "retire_controller_endpoint"
)

// Operation is an async controller mutation (§19 operations).
type Operation struct {
	ID          OperationID    `json:"id"`
	Type        OperationType  `json:"type"`
	State       OperationState `json:"state"`
	RequestJSON string         `json:"request_json"`
	ResultJSON  string         `json:"result_json,omitempty"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
}

// ParticipantPhase tracks per-node progress within an operation.
type ParticipantPhase string

const (
	PhasePending     ParticipantPhase = "pending"
	PhasePreparing   ParticipantPhase = "preparing"
	PhasePrepared    ParticipantPhase = "prepared"
	PhaseActivating  ParticipantPhase = "activating"
	PhaseVerified    ParticipantPhase = "verified"
	PhaseCommitted   ParticipantPhase = "committed"
	PhaseRollingBack ParticipantPhase = "rolling_back"
	PhaseRolledBack  ParticipantPhase = "rolled_back"
	PhaseFailed      ParticipantPhase = "failed"
)

// OperationParticipant is one node's role in an operation (§19 operation_participants).
type OperationParticipant struct {
	OperationID OperationID      `json:"operation_id"`
	NodeID      NodeID           `json:"node_id"`
	Phase       ParticipantPhase `json:"phase"`
	ErrorCode   string           `json:"error_code,omitempty"`
	UpdatedAt   time.Time        `json:"updated_at"`
}

// NodeConfigState tracks desired config rows on agents (§19 node_configs).
type NodeConfigState string

const (
	ConfigPending    NodeConfigState = "pending"
	ConfigPrepared   NodeConfigState = "prepared"
	ConfigActive     NodeConfigState = "active"
	ConfigSuperseded NodeConfigState = "superseded"
	ConfigFailed     NodeConfigState = "failed"
)

// NodeConfig is an immutable desired config version for a node.
type NodeConfig struct {
	NodeID     NodeID          `json:"node_id"`
	Version    int64           `json:"version"`
	ConfigJSON string          `json:"config_json"`
	ConfigHash string          `json:"config_hash"`
	State      NodeConfigState `json:"state"`
	CreatedAt  time.Time       `json:"created_at"`
}
