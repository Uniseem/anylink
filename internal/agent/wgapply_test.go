package agent_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"

	"github.com/FengYuchen1314/anylink/internal/agent"
	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/netlinkmgr"
	"github.com/FengYuchen1314/anylink/internal/wgmanager"
)

func TestAgentApplyDesiredWithMemoryBackend(t *testing.T) {
	root := t.TempDir()
	priv, _ := wgtypes.GeneratePrivateKey()
	cfg := domain.BaselineDesiredConfig("n1", "100.127.0.1/32", 51820)
	raw, _ := json.Marshal(cfg)
	for name, body := range map[string]string{
		"identity.json":       `{"node_id":"n1","network_id":"net1","controller_endpoints":["https://127.0.0.1:1"]}`,
		"keys/wg.key":         priv.String(),
		"keys/network.ca.pem": "ca",
		"keys/agent.crt":      "crt",
		"keys/agent.key":      "key",
	} {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	wgMem := wgmanager.NewMemoryBackend()
	nlMem := netlinkmgr.NewMemoryBackend()
	applier := &agent.ConfigApplier{
		WireGuard: &wgmanager.Manager{Backend: wgMem},
		Netlink:   &netlinkmgr.Manager{Backend: nlMem},
	}
	if err := applier.ApplyDesired(raw, root); err != nil {
		t.Fatal(err)
	}
	wgSt, err := wgMem.State("wgmesh0")
	if err != nil || wgSt.ListenPort != 51820 {
		t.Fatalf("wg=%+v err=%v", wgSt, err)
	}
	nlSt, err := nlMem.State("wgmesh0")
	if err != nil || len(nlSt.Addresses) != 1 {
		t.Fatalf("nl=%+v err=%v", nlSt, err)
	}
}
