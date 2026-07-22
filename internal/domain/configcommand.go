package domain

import "encoding/json"

// ConfigCommandAction is the agent config transaction step (§15).
type ConfigCommandAction string

const (
	ConfigCmdNone     ConfigCommandAction = "none"
	ConfigCmdPrepare  ConfigCommandAction = "prepare"
	ConfigCmdActivate ConfigCommandAction = "activate"
	ConfigCmdCommit   ConfigCommandAction = "commit"
	ConfigCmdRollback ConfigCommandAction = "rollback"
	ConfigCmdApply    ConfigCommandAction = "apply"
)

// ConfigCommand is sent to agents via heartbeat (§15 / §16).
type ConfigCommand struct {
	Action        ConfigCommandAction `json:"action"`
	OperationID   OperationID         `json:"operation_id,omitempty"`
	ConfigVersion int64               `json:"config_version,omitempty"`
	DesiredConfig json.RawMessage     `json:"desired_config,omitempty"`
	ConfigHash    string              `json:"config_hash,omitempty"`
	Signature     string              `json:"signature,omitempty"`
}

// AgentTransactionPhase reports local transaction progress to controller.
type AgentTransactionPhase string

const (
	AgentTxNone        AgentTransactionPhase = "none"
	AgentTxPreparing   AgentTransactionPhase = "preparing"
	AgentTxPrepared    AgentTransactionPhase = "prepared"
	AgentTxActivating  AgentTransactionPhase = "activating"
	AgentTxCommitted   AgentTransactionPhase = "committed"
	AgentTxRollingBack AgentTransactionPhase = "rolling_back"
	AgentTxFailed      AgentTransactionPhase = "failed"
)
