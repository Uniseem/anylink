package domain

import (
	"fmt"
	"time"
)

// LogicalNetworkState follows activation lifecycle (§9.2).
type LogicalNetworkState string

const (
	NetworkDraft      LogicalNetworkState = "draft"
	NetworkActivating LogicalNetworkState = "activating"
	NetworkActive     LogicalNetworkState = "active"
	NetworkDegraded   LogicalNetworkState = "degraded"
	NetworkDeleting   LogicalNetworkState = "deleting"
	NetworkDeleted    LogicalNetworkState = "deleted"
	NetworkFailed     LogicalNetworkState = "failed"
)

var allNetworkStates = []LogicalNetworkState{
	NetworkDraft, NetworkActivating, NetworkActive, NetworkDegraded,
	NetworkDeleting, NetworkDeleted, NetworkFailed,
}

func ParseLogicalNetworkState(s string) (LogicalNetworkState, error) {
	st := LogicalNetworkState(s)
	for _, v := range allNetworkStates {
		if st == v {
			return st, nil
		}
	}
	return "", fmt.Errorf("domain: unknown logical network state %q", s)
}

func (s LogicalNetworkState) Valid() bool {
	_, err := ParseLogicalNetworkState(string(s))
	return err == nil
}

func (s LogicalNetworkState) IsTerminal() bool {
	return s == NetworkDeleted || s == NetworkFailed
}

// LogicalNetwork is a named tree overlay (§9.1).
type LogicalNetwork struct {
	ID           LogicalNetworkID    `json:"id"`
	Name         string              `json:"name"`
	CIDR         string              `json:"cidr"` // e.g. 10.200.0.0/24
	DisplayColor string              `json:"display_color"`
	Description  string              `json:"description"`
	State        LogicalNetworkState `json:"state"`
	Revision     int64               `json:"revision"`
	CreatedAt    time.Time           `json:"created_at"`
	DeletedAt    *time.Time          `json:"deleted_at,omitempty"`
}

// Member is a node membership row with overlay /32 (§9.1 / §5.2).
type Member struct {
	NetworkID LogicalNetworkID `json:"network_id"`
	NodeID    NodeID           `json:"node_id"`
	OverlayIP string           `json:"overlay_ip"` // /32 only
	JoinedAt  time.Time        `json:"joined_at"`
	RemovedAt *time.Time       `json:"removed_at,omitempty"`
}

func (m Member) IsLive() bool {
	return m.RemovedAt == nil && m.NodeID.Valid()
}

// Edge binds a logical network to a physical link (§9.1).
type Edge struct {
	NetworkID      LogicalNetworkID `json:"network_id"`
	PhysicalLinkID PhysicalLinkID   `json:"physical_link_id"`
	AddedAt        time.Time        `json:"added_at"`
	RemovedAt      *time.Time       `json:"removed_at,omitempty"`
}

func (e Edge) IsLive() bool {
	return e.RemovedAt == nil && e.PhysicalLinkID.Valid()
}
