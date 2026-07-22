package compiler_test

import (
	"testing"
	"time"

	"github.com/FengYuchen1314/anylink/internal/compiler"
	"github.com/FengYuchen1314/anylink/internal/domain"
)

func TestGoldenTreeAllowedIPs(t *testing.T) {
	now := time.Now().UTC()
	nodes := map[domain.NodeID]domain.Node{
		"node-a": {ID: "node-a", TransportIP: "100.127.0.1/32", WGPublicKey: "ka", WGListenPort: 51820, CreatedAt: now},
		"node-b": {ID: "node-b", TransportIP: "100.127.0.2/32", WGPublicKey: "kb", WGListenPort: 51820, CreatedAt: now},
		"node-c": {ID: "node-c", TransportIP: "100.127.0.3/32", WGPublicKey: "kc", WGListenPort: 51820, CreatedAt: now},
		"node-d": {ID: "node-d", TransportIP: "100.127.0.4/32", WGPublicKey: "kd", WGListenPort: 51820, CreatedAt: now},
		"node-e": {ID: "node-e", TransportIP: "100.127.0.5/32", WGPublicKey: "ke", WGListenPort: 51820, CreatedAt: now},
	}
	links := map[domain.PhysicalLinkID]domain.PhysicalLink{
		"link-ac": {
			ID: "link-ac", InitiatorNodeID: "node-a", ListenerNodeID: "node-c",
			Endpoint: domain.Endpoint{Host: "10.0.0.1", Port: 51820}, State: domain.LinkInUse, CreatedAt: now,
		},
		"link-bc": {
			ID: "link-bc", InitiatorNodeID: "node-b", ListenerNodeID: "node-c",
			Endpoint: domain.Endpoint{Host: "10.0.0.2", Port: 51820}, State: domain.LinkInUse, CreatedAt: now,
		},
		"link-cd": {
			ID: "link-cd", InitiatorNodeID: "node-c", ListenerNodeID: "node-d",
			Endpoint: domain.Endpoint{Host: "10.0.0.3", Port: 51820}, State: domain.LinkInUse, CreatedAt: now,
		},
		"link-ce": {
			ID: "link-ce", InitiatorNodeID: "node-c", ListenerNodeID: "node-e",
			Endpoint: domain.Endpoint{Host: "10.0.0.4", Port: 51820}, State: domain.LinkInUse, CreatedAt: now,
		},
	}
	net := compiler.NetworkSpec{
		Network: domain.LogicalNetwork{ID: "net-1", Name: "demo", CIDR: "10.200.0.0/24", State: domain.NetworkActive},
		Members: []domain.Member{
			{NetworkID: "net-1", NodeID: "node-a", OverlayIP: "10.200.0.1/32", JoinedAt: now},
			{NetworkID: "net-1", NodeID: "node-b", OverlayIP: "10.200.0.2/32", JoinedAt: now},
			{NetworkID: "net-1", NodeID: "node-c", OverlayIP: "10.200.0.3/32", JoinedAt: now},
			{NetworkID: "net-1", NodeID: "node-d", OverlayIP: "10.200.0.4/32", JoinedAt: now},
			{NetworkID: "net-1", NodeID: "node-e", OverlayIP: "10.200.0.5/32", JoinedAt: now},
		},
		EdgeIDs: []domain.PhysicalLinkID{"link-ac", "link-bc", "link-cd", "link-ce"},
	}
	res, err := compiler.Compile(compiler.Input{
		Nodes: nodes, Links: links, Networks: []compiler.NetworkSpec{net}, ConfigVersion: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	cfgA := res.Configs["node-a"]
	peerC := findPeer(cfgA, "node-c")
	want := []string{"10.200.0.2/32", "10.200.0.3/32", "10.200.0.4/32", "10.200.0.5/32", "100.127.0.3/32"}
	assertAllowed(t, peerC.AllowedIPs, want)
	cfgC := res.Configs["node-c"]
	peerA := findPeer(cfgC, "node-a")
	assertAllowed(t, peerA.AllowedIPs, []string{"10.200.0.1/32", "100.127.0.1/32"})
	peerD := findPeer(cfgC, "node-d")
	assertAllowed(t, peerD.AllowedIPs, []string{"10.200.0.4/32", "100.127.0.4/32"})
	cfgD := res.Configs["node-d"]
	peerC2 := findPeer(cfgD, "node-c")
	assertAllowed(t, peerC2.AllowedIPs, []string{
		"10.200.0.1/32", "10.200.0.2/32", "10.200.0.3/32", "10.200.0.5/32", "100.127.0.3/32",
	})
	if err := compiler.ValidateTraces(res.Traces); err != nil {
		t.Fatal(err)
	}
}

func TestCompileIsDeterministicAndFormatsIPv6Endpoint(t *testing.T) {
	now := time.Now().UTC()
	input := compiler.Input{
		Nodes: map[domain.NodeID]domain.Node{
			"node-a": {ID: "node-a", TransportIP: "100.127.0.1/32", WGPublicKey: "ka", WGListenPort: 51820, CreatedAt: now},
			"node-b": {ID: "node-b", TransportIP: "100.127.0.2/32", WGPublicKey: "kb", WGListenPort: 51820, CreatedAt: now},
		},
		Links: map[domain.PhysicalLinkID]domain.PhysicalLink{
			"link-ab": {
				ID: "link-ab", InitiatorNodeID: "node-a", ListenerNodeID: "node-b",
				Endpoint: domain.Endpoint{Host: "2001:db8::10", Port: 51820}, State: domain.LinkReadyUnused, CreatedAt: now,
			},
		},
		ConfigVersion: 2,
	}
	var firstHash string
	for i := 0; i < 20; i++ {
		res, err := compiler.Compile(input)
		if err != nil {
			t.Fatal(err)
		}
		cfg := res.Configs["node-a"]
		if got := findPeer(cfg, "node-b").Endpoint; got != "[2001:db8::10]:51820" {
			t.Fatalf("IPv6 endpoint=%q", got)
		}
		if i == 0 {
			firstHash = cfg.ConfigHash
		} else if cfg.ConfigHash != firstHash {
			t.Fatalf("nondeterministic config hash: %s != %s", cfg.ConfigHash, firstHash)
		}
	}
}

func findPeer(cfg *domain.DesiredConfig, id string) domain.WireGuardPeer {
	for _, p := range cfg.WireGuard.Peers {
		if p.NodeID == id {
			return p
		}
	}
	return domain.WireGuardPeer{}
}

func assertAllowed(t *testing.T, got, want []string) {
	t.Helper()
	m := map[string]struct{}{}
	for _, w := range want {
		m[w] = struct{}{}
	}
	for _, g := range got {
		delete(m, g)
	}
	if len(m) > 0 {
		t.Fatalf("missing allowed ips: got=%v want=%v", got, want)
	}
}
