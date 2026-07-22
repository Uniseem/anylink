package domain

import (
	"fmt"
	"time"
)

// NodeState follows baseline §6.
type NodeState string

const (
	NodePending        NodeState = "pending"
	NodeInstalling     NodeState = "installing"
	NodeRegistered     NodeState = "registered"
	NodeOnlineUnlinked NodeState = "online_unlinked"
	NodeOnlineLinked   NodeState = "online_linked"
	NodeDegraded       NodeState = "degraded"
	NodeOffline        NodeState = "offline"
	NodeUpdating       NodeState = "updating"
	NodeDeleting       NodeState = "deleting"
	NodeDeleted        NodeState = "deleted"
	NodeFailed         NodeState = "failed"
)

var allNodeStates = []NodeState{
	NodePending, NodeInstalling, NodeRegistered,
	NodeOnlineUnlinked, NodeOnlineLinked, NodeDegraded, NodeOffline,
	NodeUpdating, NodeDeleting, NodeDeleted, NodeFailed,
}

// ParseNodeState validates a persisted/API node state string.
func ParseNodeState(s string) (NodeState, error) {
	st := NodeState(s)
	for _, v := range allNodeStates {
		if st == v {
			return st, nil
		}
	}
	return "", fmt.Errorf("domain: unknown node state %q", s)
}

func (s NodeState) Valid() bool {
	_, err := ParseNodeState(string(s))
	return err == nil
}

func (s NodeState) IsTerminal() bool {
	return s == NodeDeleted || s == NodeFailed
}

func (s NodeState) IsLive() bool {
	return s.Valid() && !s.IsTerminal()
}

// Node is a WireMesh agent (§19 nodes).
type Node struct {
	ID                   NodeID     `json:"id"`
	Name                 string     `json:"name"`
	TransportIP          string     `json:"transport_ip"`  // /32 string, e.g. 100.127.0.1/32
	WGPublicKey          string     `json:"wg_public_key"` // hex
	WGListenPort         uint16     `json:"wg_listen_port"`
	State                NodeState  `json:"state"`
	DesiredConfigVersion int64      `json:"desired_config_version"`
	AppliedConfigVersion int64      `json:"applied_config_version"`
	CreatedAt            time.Time  `json:"created_at"`
	DeletedAt            *time.Time `json:"deleted_at,omitempty"`
}

// CanCreatePhysicalLink reports whether the node may participate in link creation.
func (n *Node) CanCreatePhysicalLink() bool {
	if n == nil || !n.State.IsLive() {
		return false
	}
	switch n.State {
	case NodeOnlineUnlinked, NodeOnlineLinked, NodeDegraded:
		return true
	default:
		return false
	}
}
