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

func TestTransactionPrepareActivate(t *testing.T) {
	root := t.TempDir()
	priv, _ := wgtypes.GeneratePrivateKey()
	cfg1 := domain.BaselineDesiredConfig("n1", "100.127.0.1/32", 51820)
	cfg1.ConfigVersion = 1
	raw1, _ := json.Marshal(cfg1)
	cfg2 := domain.BaselineDesiredConfig("n1", "100.127.0.2/32", 51820)
	cfg2.ConfigVersion = 2
	raw2, _ := json.Marshal(cfg2)
	setupAgentDir(t, root, priv.String())
	store := agent.NewConfigStore(root)
	wgMem := wgmanager.NewMemoryBackend()
	applier := &agent.ConfigApplier{
		WireGuard: &wgmanager.Manager{Backend: wgMem},
		Netlink:   &netlinkmgr.Manager{Backend: netlinkmgr.NewMemoryBackend()},
	}
	runner := &agent.TransactionRunner{Store: store, Applier: applier, Root: root}
	if err := store.StageVersion(1, raw1); err != nil {
		t.Fatal(err)
	}
	if err := store.PromoteActive(1); err != nil {
		t.Fatal(err)
	}
	cmd := &domain.ConfigCommand{
		Action: domain.ConfigCmdPrepare, ConfigVersion: 2, DesiredConfig: raw2,
	}
	if err := runner.HandleCommand(cmd); err != nil {
		t.Fatal(err)
	}
	phase, ver, _ := runner.CurrentPhase()
	if phase != domain.AgentTxPrepared || ver != 2 {
		t.Fatalf("phase=%s ver=%d", phase, ver)
	}
	if err := runner.HandleCommand(&domain.ConfigCommand{Action: domain.ConfigCmdActivate}); err != nil {
		t.Fatal(err)
	}
	if err := runner.HandleCommand(&domain.ConfigCommand{Action: domain.ConfigCmdCommit}); err != nil {
		t.Fatal(err)
	}
	v, _ := store.ActiveVersion()
	if v != 2 {
		t.Fatalf("active=%d", v)
	}
}

func setupAgentDir(t *testing.T, root, wgKey string) {
	t.Helper()
	for name, body := range map[string]string{
		"identity.json":       `{"node_id":"n1","network_id":"net1","controller_endpoints":["https://127.0.0.1:1"]}`,
		"keys/wg.key":         wgKey,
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
}
