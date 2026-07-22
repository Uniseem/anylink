package operation_test

import (
	"testing"

	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/operation"
)

func TestCreatePhysicalLinkListenerFirst(t *testing.T) {
	meta := operation.RequestMeta{
		PhysicalLinkID:  "link-1",
		InitiatorNodeID: "node-i",
		ListenerNodeID:  "node-l",
	}
	participants := []domain.NodeID{"node-i", "node-l", "node-x"}
	order := operation.BuildActivationOrder(domain.OpTypeCreatePhysicalLink, meta, participants)
	if len(order) < 2 || order[0] != "node-l" || order[1] != "node-i" {
		t.Fatalf("order=%v", order)
	}
}
