package agent_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/FengYuchen1314/anylink/internal/agent"
)

func TestConfigStoreAtomic(t *testing.T) {
	root := t.TempDir()
	store := agent.NewConfigStore(root)
	cfg := []byte(`{"schema_version":1}`)
	if err := store.SaveDesired(1, cfg); err != nil {
		t.Fatal(err)
	}
	v, err := store.ActiveVersion()
	if err != nil || v != 1 {
		t.Fatalf("v=%d err=%v", v, err)
	}
	if err := store.RecoverIncomplete(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "config", "versions", "1.json")); err != nil {
		t.Fatal(err)
	}
}

func TestLoadMaterialLegacyLayout(t *testing.T) {
	root := t.TempDir()
	idDir := filepath.Join(root, "identity")
	if err := os.MkdirAll(idDir, 0o700); err != nil {
		t.Fatal(err)
	}
	identity := `{"node_id":"n1","network_id":"net1","transport_ip":"100.127.0.1/32","controller_endpoints":["https://127.0.0.1:8443"]}`
	for name, body := range map[string]string{
		"node.json": identity, "network.ca.pem": "ca", "node.crt.pem": "crt", "agent.key.pem": "key",
	} {
		if err := os.WriteFile(filepath.Join(idDir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mat, err := agent.LoadMaterial(root)
	if err != nil {
		t.Fatal(err)
	}
	if mat.Identity.NodeID != "n1" {
		t.Fatal(mat.Identity.NodeID)
	}
}
