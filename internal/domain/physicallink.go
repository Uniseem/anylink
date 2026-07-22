package domain

import (
	"fmt"
	"time"
)

// PhysicalLinkState follows baseline §8.6.
type PhysicalLinkState string

const (
	LinkDraft              PhysicalLinkState = "draft"
	LinkPreparingListener  PhysicalLinkState = "preparing_listener"
	LinkPreparingInitiator PhysicalLinkState = "preparing_initiator"
	LinkHandshaking        PhysicalLinkState = "handshaking"
	LinkReadyUnused        PhysicalLinkState = "ready_unused"
	LinkInUse              PhysicalLinkState = "in_use"
	LinkDegraded           PhysicalLinkState = "degraded"
	LinkDown               PhysicalLinkState = "down"
	LinkUpdating           PhysicalLinkState = "updating"
	LinkDeleting           PhysicalLinkState = "deleting"
	LinkDeleted            PhysicalLinkState = "deleted"
	LinkFailed             PhysicalLinkState = "failed"
)

var allLinkStates = []PhysicalLinkState{
	LinkDraft, LinkPreparingListener, LinkPreparingInitiator, LinkHandshaking,
	LinkReadyUnused, LinkInUse, LinkDegraded, LinkDown, LinkUpdating,
	LinkDeleting, LinkDeleted, LinkFailed,
}

func ParsePhysicalLinkState(s string) (PhysicalLinkState, error) {
	st := PhysicalLinkState(s)
	for _, v := range allLinkStates {
		if st == v {
			return st, nil
		}
	}
	return "", fmt.Errorf("domain: unknown physical link state %q", s)
}

func (s PhysicalLinkState) Valid() bool {
	_, err := ParsePhysicalLinkState(string(s))
	return err == nil
}

func (s PhysicalLinkState) IsTerminal() bool {
	return s == LinkDeleted || s == LinkFailed
}

func (s PhysicalLinkState) IsLive() bool {
	return s.Valid() && !s.IsTerminal()
}

func (s PhysicalLinkState) IsUsableForLogicalNetwork() bool {
	switch s {
	case LinkReadyUnused, LinkInUse:
		return true
	default:
		return false
	}
}

// PhysicalLink is a directed initiator→listener adjacency (§8.1).
type PhysicalLink struct {
	ID                  PhysicalLinkID    `json:"id"`
	Name                string            `json:"name"`
	InitiatorNodeID     NodeID            `json:"initiator_node_id"`
	ListenerNodeID      NodeID            `json:"listener_node_id"`
	Endpoint            Endpoint          `json:"endpoint"`
	PersistentKeepalive uint16            `json:"persistent_keepalive"` // initiator-side default 25 (§4 invariant 12)
	MTU                 *uint16           `json:"mtu,omitempty"`
	State               PhysicalLinkState `json:"state"`
	LastHandshake       *time.Time        `json:"last_handshake,omitempty"`
	CreatedAt           time.Time         `json:"created_at"`
	DeletedAt           *time.Time        `json:"deleted_at,omitempty"`
}

// DefaultInitiatorKeepalive is the v1 default for initiator peers (§4 invariant 12).
const DefaultInitiatorKeepalive uint16 = 25

// DefaultListenerKeepalive is 0 on listener peers (§4 invariant 13).
const DefaultListenerKeepalive uint16 = 0

// RolesFrozen returns true once the link leaves draft (§1.3 / §4 invariant 8).
func (l *PhysicalLink) RolesFrozen() bool {
	if l == nil {
		return false
	}
	return l.State != LinkDraft
}

// PeerNode returns the opposite endpoint of nodeID on this link.
func (l *PhysicalLink) PeerNode(nodeID NodeID) (NodeID, bool) {
	if l == nil {
		return "", false
	}
	if l.InitiatorNodeID == nodeID {
		return l.ListenerNodeID, true
	}
	if l.ListenerNodeID == nodeID {
		return l.InitiatorNodeID, true
	}
	return "", false
}
