package domain_test

import (
	"encoding/json"
	"testing"

	"github.com/FengYuchen1314/anylink/internal/domain"
)

func TestBaselineDesiredConfig(t *testing.T) {
	cfg := domain.BaselineDesiredConfig("node-1", "100.127.0.5/32", 51820)
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	got, err := domain.ParseDesiredConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.WireGuard.InterfaceName != "wgmesh0" || len(got.WireGuard.Peers) != 0 {
		t.Fatalf("%+v", got.WireGuard)
	}
}
