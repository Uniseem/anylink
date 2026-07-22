package operation

import (
	"encoding/json"
	"sort"

	"github.com/FengYuchen1314/anylink/internal/domain"
)

// RequestMeta is stored in operations.request_json.
type RequestMeta struct {
	LogicalNetworkID                 string            `json:"logical_network_id,omitempty"`
	PhysicalLinkID                   string            `json:"physical_link_id,omitempty"`
	NodeID                           string            `json:"node_id,omitempty"`
	ParentNodeID                     string            `json:"parent_node_id,omitempty"`
	InitiatorNodeID                  string            `json:"initiator_node_id,omitempty"`
	ListenerNodeID                   string            `json:"listener_node_id,omitempty"`
	PreviousLinkState                string            `json:"previous_link_state,omitempty"`
	PreviousEndpointHost             string            `json:"previous_endpoint_host,omitempty"`
	PreviousEndpointPort             uint16            `json:"previous_endpoint_port,omitempty"`
	PreviousNetworkState             string            `json:"previous_network_state,omitempty"`
	ControllerEndpointID             string            `json:"controller_endpoint_id,omitempty"`
	PreviousControllerEndpointStates map[string]string `json:"previous_controller_endpoint_states,omitempty"`
	ActivationOrder                  []domain.NodeID   `json:"activation_order,omitempty"`
}

// BuildActivationOrder returns deterministic ACTIVATE sequence (§15.2).
func BuildActivationOrder(opType domain.OperationType, req RequestMeta, participants []domain.NodeID) []domain.NodeID {
	set := map[domain.NodeID]struct{}{}
	for _, id := range participants {
		set[id] = struct{}{}
	}
	switch opType {
	case domain.OpTypeCreatePhysicalLink:
		listener := domain.NodeID(req.ListenerNodeID)
		initiator := domain.NodeID(req.InitiatorNodeID)
		order := make([]domain.NodeID, 0, 2)
		if _, ok := set[listener]; ok {
			order = append(order, listener)
		}
		if initiator != "" && initiator != listener {
			if _, ok := set[initiator]; ok {
				order = append(order, initiator)
			}
		}
		for _, id := range sortedParticipants(participants) {
			if id == listener || id == initiator {
				continue
			}
			order = append(order, id)
		}
		return order
	case domain.OpTypeAddLeaf:
		leaf := domain.NodeID(req.NodeID)
		parent := domain.NodeID(req.ParentNodeID)
		if _, ok := set[leaf]; ok {
			order := []domain.NodeID{}
			if _, ok := set[leaf]; ok {
				order = append(order, leaf)
			}
			if parent != "" {
				if _, ok := set[parent]; ok {
					order = append(order, parent)
				}
			}
			for _, id := range sortedParticipants(participants) {
				if id == leaf || id == parent {
					continue
				}
				order = append(order, id)
			}
			return order
		}
	}
	return sortedParticipants(participants)
}

func sortedParticipants(in []domain.NodeID) []domain.NodeID {
	out := append([]domain.NodeID(nil), in...)
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// EncodeRequestMeta serializes operation metadata including activation order.
func EncodeRequestMeta(meta RequestMeta) string {
	b, _ := json.Marshal(meta)
	return string(b)
}

// ParseRequestMeta decodes operations.request_json.
func ParseRequestMeta(raw string) RequestMeta {
	var m RequestMeta
	_ = json.Unmarshal([]byte(raw), &m)
	return m
}

// NextActivatable returns the node that may ACTIVATE given current phases.
func NextActivatable(order []domain.NodeID, phases map[domain.NodeID]domain.ParticipantPhase) (domain.NodeID, bool) {
	for _, id := range order {
		ph := phases[id]
		switch ph {
		case domain.PhaseCommitted, domain.PhaseActivating:
			continue
		case domain.PhasePrepared:
			return id, true
		default:
			return "", false
		}
	}
	return "", false
}

// RollbackOrder reverses activation sequence for rollback (§15.4).
func RollbackOrder(order []domain.NodeID) []domain.NodeID {
	out := append([]domain.NodeID(nil), order...)
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}
