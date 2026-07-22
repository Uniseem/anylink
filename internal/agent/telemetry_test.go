package agent_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/FengYuchen1314/anylink/internal/agent"
	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/wgmanager"
)

func TestCollectLinkHandshakesRequiresFreshMetrics(t *testing.T) {
	root := t.TempDir()
	store := agent.NewConfigStore(root)
	cfg := domain.BaselineDesiredConfig("node-a", "10.0.0.1/32", 51820)
	cfg.WireGuard.Peers = []domain.WireGuardPeer{{
		NodeID: "node-b", PublicKey: "peer-pub-b", AllowedIPs: []string{"10.0.0.2/32"},
	}}
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.StageVersion(1, raw); err != nil {
		t.Fatal(err)
	}
	if err := store.PromoteActive(1); err != nil {
		t.Fatal(err)
	}

	mem := wgmanager.NewMemoryBackend()
	applier := &agent.ConfigApplier{WireGuard: &wgmanager.Manager{Backend: mem}}
	_ = mem.Apply(wgmanager.DeviceConfig{InterfaceName: "wgmesh0"})

	if got := agent.CollectLinkHandshakes(root, applier); len(got) != 0 {
		t.Fatalf("expected no reports without handshake, got %v", got)
	}

	now := time.Now().UTC()
	mem.SetPeerMetrics("wgmesh0", []wgmanager.PeerMetrics{{
		PublicKey: "peer-pub-b", LastHandshake: &now,
	}})
	got := agent.CollectLinkHandshakes(root, applier)
	if len(got) != 1 || got[0].PeerNodeID != "node-b" {
		t.Fatalf("got %v", got)
	}

	stale := now.Add(-10 * time.Minute)
	mem.SetPeerMetrics("wgmesh0", []wgmanager.PeerMetrics{{
		PublicKey: "peer-pub-b", LastHandshake: &stale,
	}})
	if got := agent.CollectLinkHandshakes(root, applier); len(got) != 0 {
		t.Fatalf("stale handshake should not report: %v", got)
	}
}
