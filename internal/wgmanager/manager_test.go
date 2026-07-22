package wgmanager_test

import (
	"encoding/json"
	"testing"

	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"

	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/wgmanager"
)

func TestApplyWireGuardPeers(t *testing.T) {
	priv, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	pub := priv.PublicKey()
	peerPriv, _ := wgtypes.GeneratePrivateKey()
	peerPub := peerPriv.PublicKey()

	cfg := domain.DesiredConfig{
		SchemaVersion: 1,
		NodeID:        "node-a",
		ConfigVersion: 1,
		WireGuard: domain.WireGuardConfig{
			InterfaceName: "wgmesh0",
			ListenPort:    51820,
			Peers: []domain.WireGuardPeer{{
				NodeID:              "node-b",
				PublicKey:           peerPub.String(),
				Endpoint:            "203.0.113.20:51821",
				PersistentKeepalive: 25,
				AllowedIPs:          []string{"100.127.0.2/32", "10.200.0.2/32"},
			}},
		},
	}
	mem := wgmanager.NewMemoryBackend()
	mgr := &wgmanager.Manager{Backend: mem}
	if err := mgr.ApplyWireGuard(&cfg, priv.String()); err != nil {
		t.Fatal(err)
	}
	st, err := mgr.Metrics("wgmesh0")
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Peers) != 1 {
		t.Fatalf("peers=%d", len(st.Peers))
	}
	if st.Peers[0].PublicKey != peerPub.String() {
		t.Fatalf("pub=%s", st.Peers[0].PublicKey)
	}
	if st.Peers[0].Endpoint != "203.0.113.20:51821" {
		t.Fatalf("ep=%s", st.Peers[0].Endpoint)
	}
	if st.Peers[0].PersistentKA != 25 {
		t.Fatalf("ka=%d", st.Peers[0].PersistentKA)
	}
	_ = pub
}

func TestParseDesiredConfigBaseline(t *testing.T) {
	raw, _ := json.Marshal(domain.BaselineDesiredConfig("n1", "100.127.0.3/32", 51820))
	cfg, err := domain.ParseDesiredConfig(raw)
	if err != nil || cfg.WireGuard.InterfaceName != "wgmesh0" {
		t.Fatalf("err=%v cfg=%+v", err, cfg)
	}
}

func TestParsePrivateKeyHex(t *testing.T) {
	priv, _ := wgtypes.GeneratePrivateKey()
	got, err := wgmanager.ParsePrivateKeyHex(priv.String())
	if err != nil || got != priv {
		t.Fatalf("err=%v", err)
	}
}
