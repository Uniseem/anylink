package agent_test

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"

	"github.com/FengYuchen1314/anylink/internal/agent"
	"github.com/FengYuchen1314/anylink/internal/compiler"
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
	cmd := signedConfigCommand(t, domain.ConfigCmdPrepare, "", 2, raw2)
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

type failOnceNetlinkBackend struct {
	memory *netlinkmgr.MemoryBackend
	failed bool
}

func (b *failOnceNetlinkBackend) Apply(intent netlinkmgr.NetlinkIntent) error {
	if !b.failed {
		b.failed = true
		return fmt.Errorf("injected netlink failure")
	}
	return b.memory.Apply(intent)
}

func (b *failOnceNetlinkBackend) State(name string) (*netlinkmgr.LinkState, error) {
	return b.memory.State(name)
}

func TestPrepareFailureRestoresPreviousConfigAndReportsRollback(t *testing.T) {
	root := t.TempDir()
	priv, _ := wgtypes.GeneratePrivateKey()
	setupAgentDir(t, root, priv.String())
	store := agent.NewConfigStore(root)
	cfg1 := domain.BaselineDesiredConfig("n1", "100.127.0.1/32", 51820)
	cfg1.ConfigVersion = 1
	raw1, _ := json.Marshal(cfg1)
	cfg2 := domain.BaselineDesiredConfig("n1", "100.127.0.2/32", 51820)
	cfg2.ConfigVersion = 2
	raw2, _ := json.Marshal(cfg2)
	if err := store.StageVersion(1, raw1); err != nil {
		t.Fatal(err)
	}
	if err := store.PromoteActive(1); err != nil {
		t.Fatal(err)
	}
	backend := &failOnceNetlinkBackend{memory: netlinkmgr.NewMemoryBackend()}
	runner := &agent.TransactionRunner{
		Store: store, Root: root,
		Applier: &agent.ConfigApplier{
			WireGuard: &wgmanager.Manager{Backend: wgmanager.NewMemoryBackend()},
			Netlink:   &netlinkmgr.Manager{Backend: backend},
		},
	}
	err := runner.HandleCommand(signedConfigCommand(t, domain.ConfigCmdPrepare, "op-failure", 2, raw2))
	if err == nil {
		t.Fatal("expected injected apply failure")
	}
	phase, version, opID := runner.CurrentPhase()
	if phase != domain.AgentTxRollingBack || version != 1 || opID != "op-failure" {
		t.Fatalf("phase=%s version=%d op=%s", phase, version, opID)
	}
}

func TestPrepareValidationFailureReportsFailed(t *testing.T) {
	root := t.TempDir()
	priv, _ := wgtypes.GeneratePrivateKey()
	setupAgentDir(t, root, priv.String())
	store := agent.NewConfigStore(root)
	cfg1 := domain.BaselineDesiredConfig("n1", "100.127.0.1/32", 51820)
	cfg1.ConfigVersion = 1
	raw1, _ := json.Marshal(cfg1)
	if err := store.StageVersion(1, raw1); err != nil {
		t.Fatal(err)
	}
	if err := store.PromoteActive(1); err != nil {
		t.Fatal(err)
	}
	runner := &agent.TransactionRunner{Store: store, Root: root}
	badRaw := json.RawMessage(`{}`)
	err := runner.HandleCommand(&domain.ConfigCommand{
		Action: domain.ConfigCmdPrepare, ConfigVersion: 2, DesiredConfig: badRaw, OperationID: "op-invalid",
		Signature: hex.EncodeToString(ed25519.Sign(testCommandPrivateKey, badRaw)),
	})
	if err == nil {
		t.Fatal("expected config validation failure")
	}
	phase, version, opID := runner.CurrentPhase()
	if phase != domain.AgentTxFailed || version != 2 || opID != "op-invalid" {
		t.Fatalf("phase=%s version=%d op=%s", phase, version, opID)
	}
}

func TestActivateRetryPreservesRollbackVersion(t *testing.T) {
	root := t.TempDir()
	priv, _ := wgtypes.GeneratePrivateKey()
	setupAgentDir(t, root, priv.String())
	store := agent.NewConfigStore(root)
	cfg1 := domain.BaselineDesiredConfig("n1", "100.127.0.1/32", 51820)
	cfg1.ConfigVersion = 1
	raw1, _ := json.Marshal(cfg1)
	cfg2 := domain.BaselineDesiredConfig("n1", "100.127.0.2/32", 51820)
	cfg2.ConfigVersion = 2
	raw2, _ := json.Marshal(cfg2)
	if err := store.StageVersion(1, raw1); err != nil {
		t.Fatal(err)
	}
	if err := store.PromoteActive(1); err != nil {
		t.Fatal(err)
	}
	runner := &agent.TransactionRunner{
		Store: store, Root: root,
		Applier: &agent.ConfigApplier{
			WireGuard: &wgmanager.Manager{Backend: wgmanager.NewMemoryBackend()},
			Netlink:   &netlinkmgr.Manager{Backend: netlinkmgr.NewMemoryBackend()},
		},
	}
	prepare := signedConfigCommand(t, domain.ConfigCmdPrepare, "op-retry", 2, raw2)
	if err := runner.HandleCommand(prepare); err != nil {
		t.Fatal(err)
	}
	activate := &domain.ConfigCommand{Action: domain.ConfigCmdActivate, OperationID: "op-retry", ConfigVersion: 2}
	if err := runner.HandleCommand(activate); err != nil {
		t.Fatal(err)
	}
	if err := runner.HandleCommand(activate); err != nil {
		t.Fatal(err)
	}
	if err := runner.HandleCommand(signedConfigCommand(t, domain.ConfigCmdRollback, "op-retry", 1, raw1)); err != nil {
		t.Fatal(err)
	}
	if active, err := store.ActiveVersion(); err != nil || active != 1 {
		t.Fatalf("active=%d err=%v", active, err)
	}
}

var testCommandPrivateKey = ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))

func signedConfigCommand(t *testing.T, action domain.ConfigCommandAction, opID domain.OperationID, version int64, raw json.RawMessage) *domain.ConfigCommand {
	t.Helper()
	var cfg domain.DesiredConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	hash, err := compiler.HashDesired(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	return &domain.ConfigCommand{
		Action: action, OperationID: opID, ConfigVersion: version, DesiredConfig: raw,
		ConfigHash: hash, Signature: hex.EncodeToString(ed25519.Sign(testCommandPrivateKey, raw)),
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
		"keys/command.pub":    hex.EncodeToString(testCommandPrivateKey.Public().(ed25519.PublicKey)),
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
