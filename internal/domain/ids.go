// Package domain holds WireMesh core entities, state machines, and invariants (T01 / §6–§9).
package domain

import (
	"fmt"
	"strings"
)

// NodeID identifies a registered node.
type NodeID string

func (id NodeID) String() string { return string(id) }

func (id NodeID) Valid() bool { return id != "" }

// PhysicalLinkID identifies a physical WireGuard adjacency.
type PhysicalLinkID string

func (id PhysicalLinkID) String() string { return string(id) }

func (id PhysicalLinkID) Valid() bool { return id != "" }

// LogicalNetworkID identifies a named tree-shaped overlay network.
type LogicalNetworkID string

func (id LogicalNetworkID) String() string { return string(id) }

func (id LogicalNetworkID) Valid() bool { return id != "" }

// ControllerEndpointID identifies a controller HTTPS access address.
type ControllerEndpointID string

func (id ControllerEndpointID) String() string { return string(id) }

func (id ControllerEndpointID) Valid() bool { return id != "" }

// OperationID identifies an async controller mutation.
type OperationID string

func (id OperationID) String() string { return string(id) }

func (id OperationID) Valid() bool { return id != "" }

// NodePairKey is the canonical key for unordered live node pairs (§4 invariant 5).
type NodePairKey string

// CanonicalNodePair returns a stable key for two distinct node IDs (lexicographic order).
func CanonicalNodePair(a, b NodeID) (NodePairKey, error) {
	if !a.Valid() || !b.Valid() {
		return "", fmt.Errorf("domain: invalid node id")
	}
	if a == b {
		return "", fmt.Errorf("domain: self pair")
	}
	s, t := string(a), string(b)
	if strings.Compare(s, t) > 0 {
		s, t = t, s
	}
	return NodePairKey(s + "|" + t), nil
}
