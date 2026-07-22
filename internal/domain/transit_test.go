package domain_test

import (
	"testing"

	"github.com/FengYuchen1314/anylink/internal/apperror"
	"github.com/FengYuchen1314/anylink/internal/domain"
)

func TestValidateNodeDeletionTransit(t *testing.T) {
	netID := domain.LogicalNetworkID("net-1")
	nets := []domain.LogicalNetwork{{ID: netID, State: domain.NetworkActive}}
	members := map[domain.LogicalNetworkID][]domain.Member{
		netID: {
			{NodeID: "a", OverlayIP: "10.0.0.1/32"},
			{NodeID: "b", OverlayIP: "10.0.0.2/32"},
			{NodeID: "c", OverlayIP: "10.0.0.3/32"},
		},
	}
	edges := map[domain.LogicalNetworkID][]domain.UndirectedEdge{
		netID: {{A: "a", B: "b"}, {A: "b", B: "c"}},
	}
	err := domain.ValidateNodeDeletion("b", nets, members, edges)
	if err == nil || domain.ErrCode(err) != apperror.NodeIsTransit {
		t.Fatalf("got %v", err)
	}
	err = domain.ValidateNodeDeletion("c", nets, members, edges)
	if err == nil || domain.ErrCode(err) != apperror.RemoveLeafOnly {
		t.Fatalf("got %v", err)
	}
}
