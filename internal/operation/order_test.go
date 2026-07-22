package operation_test

import (
	"testing"

	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/operation"
)

func TestAddLeafActivationOrder(t *testing.T) {
	order := operation.BuildActivationOrder(domain.OpTypeAddLeaf, operation.RequestMeta{
		NodeID: "node-us", ParentNodeID: "node-jp",
	}, []domain.NodeID{"node-sh", "node-jp", "node-us"})
	if len(order) != 3 || order[0] != "node-us" || order[1] != "node-jp" {
		t.Fatalf("%v", order)
	}
}

func TestRollbackOrder(t *testing.T) {
	got := operation.RollbackOrder([]domain.NodeID{"a", "b", "c"})
	if got[0] != "c" || got[2] != "a" {
		t.Fatalf("%v", got)
	}
}
