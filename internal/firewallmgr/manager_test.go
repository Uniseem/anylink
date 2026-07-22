package firewallmgr_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/firewallmgr"
)

func TestMemoryBackendApply(t *testing.T) {
	be := firewallmgr.NewMemoryBackend()
	mgr := &firewallmgr.Manager{Backend: be}
	raw, _ := json.Marshal(map[string]string{
		"source_set": "net_a", "destination_set": "net_a", "action": "accept",
	})
	cfg := &domain.DesiredConfig{
		Firewall: domain.FirewallConfig{
			MemberSets:   map[string][]string{"net_a": {"10.200.0.1", "10.200.0.2"}},
			ForwardRules: []json.RawMessage{raw},
		},
	}
	if err := mgr.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	st, err := be.State()
	if err != nil || len(st.MemberSets["net_a"]) != 2 {
		t.Fatalf("%+v %v", st, err)
	}
}

func TestNFTScriptScopesDropPolicyToWireMeshInterface(t *testing.T) {
	script := firewallmgr.RenderNFTScript(firewallmgr.Intent{InterfaceName: "wgmesh0", MemberSets: map[string][]string{}})
	for _, want := range []string{`policy accept`, `iifname "wgmesh0" oifname "wgmesh0"`, `chain wiremesh_forward`} {
		if !strings.Contains(script, want) {
			t.Fatalf("script missing %q:\n%s", want, script)
		}
	}
	if strings.Contains(script, "policy drop") {
		t.Fatalf("script globally drops host forwarding:\n%s", script)
	}
}
