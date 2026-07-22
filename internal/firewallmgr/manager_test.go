package firewallmgr_test

import (
	"encoding/json"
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
