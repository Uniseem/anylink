package compiler_test

import (
	"testing"
	"time"

	"github.com/FengYuchen1314/anylink/internal/compiler"
	"github.com/FengYuchen1314/anylink/internal/domain"
)

func TestMixedStatePrefixValidation(t *testing.T) {
	now := time.Now().UTC()
	nodes := map[domain.NodeID]domain.Node{
		"node-a": {ID: "node-a", TransportIP: "100.127.0.1/32", WGPublicKey: "ka", WGListenPort: 51820, CreatedAt: now},
		"node-b": {ID: "node-b", TransportIP: "100.127.0.2/32", WGPublicKey: "kb", WGListenPort: 51820, CreatedAt: now},
		"node-c": {ID: "node-c", TransportIP: "100.127.0.3/32", WGPublicKey: "kc", WGListenPort: 51820, CreatedAt: now},
	}
	links := map[domain.PhysicalLinkID]domain.PhysicalLink{
		"link-ab": {ID: "link-ab", InitiatorNodeID: "node-a", ListenerNodeID: "node-b", State: domain.LinkInUse, CreatedAt: now},
		"link-bc": {ID: "link-bc", InitiatorNodeID: "node-b", ListenerNodeID: "node-c", State: domain.LinkInUse, CreatedAt: now},
	}
	net := compiler.NetworkSpec{
		Network: domain.LogicalNetwork{ID: "net-1", CIDR: "10.200.0.0/24", State: domain.NetworkActive},
		Members: []domain.Member{
			{NodeID: "node-a", OverlayIP: "10.200.0.1/32", JoinedAt: now},
			{NodeID: "node-b", OverlayIP: "10.200.0.2/32", JoinedAt: now},
			{NodeID: "node-c", OverlayIP: "10.200.0.3/32", JoinedAt: now},
		},
		EdgeIDs: []domain.PhysicalLinkID{"link-ab", "link-bc"},
	}
	oldRes, err := compiler.Compile(compiler.Input{Nodes: nodes, Links: links, Networks: []compiler.NetworkSpec{net}, ConfigVersion: 1})
	if err != nil {
		t.Fatal(err)
	}
	newRes, err := compiler.Compile(compiler.Input{Nodes: nodes, Links: links, Networks: []compiler.NetworkSpec{net}, ConfigVersion: 2})
	if err != nil {
		t.Fatal(err)
	}
	order := []domain.NodeID{"node-c", "node-b", "node-a"}
	if err := compiler.ValidateMixedStatePrefixes(order, oldRes.Configs, newRes.Configs, links, []compiler.NetworkSpec{net}, nodes); err != nil {
		t.Fatal(err)
	}
}
