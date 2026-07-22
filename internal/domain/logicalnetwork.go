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
	ID           LogicalNetworkID
	Name         string
	CIDR         string // e.g. 10.200.0.0/24
	DisplayColor string
	Description  string
	State        LogicalNetworkState
	Revision     int64
	CreatedAt    time.Time
	DeletedAt    *time.Time
}

// Member is a node membership row with overlay /32 (§9.1 / §5.2).
type Member struct {
	NetworkID LogicalNetworkID
	NodeID    NodeID
	OverlayIP string // /32 only
	JoinedAt  time.Time
	RemovedAt *time.Time
}

func (m Member) IsLive() bool {
	return m.RemovedAt == nil && m.NodeID.Valid()
}

// Edge binds a logical network to a physical link (§9.1).
type Edge struct {
	NetworkID      LogicalNetworkID
	PhysicalLinkID PhysicalLinkID
	AddedAt        time.Time
	RemovedAt      *time.Time
}

func (e Edge) IsLive() bool {
	return e.RemovedAt == nil && e.PhysicalLinkID.Valid()
}
