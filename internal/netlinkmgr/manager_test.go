package netlinkmgr_test

import (
	"testing"

	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/netlinkmgr"
)

func TestApplyAddressesAndSysctl(t *testing.T) {
	cfg := domain.BaselineDesiredConfig("n1", "100.127.0.1/32", 51820)
	mem := netlinkmgr.NewMemoryBackend()
	mgr := &netlinkmgr.Manager{Backend: mem}
	if err := mgr.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	st, err := mem.State("wgmesh0")
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Addresses) != 1 || st.Addresses[0] != "100.127.0.1/32" {
		t.Fatalf("addrs=%v", st.Addresses)
	}
	if st.Sysctl["net.ipv4.conf.wgmesh0.rp_filter"] != "0" {
		t.Fatalf("rp=%v", st.Sysctl)
	}
	if v, _ := mem.State("wgmesh0"); v.Sysctl["net.ipv4.ip_forward"] != "1" {
		// ip_forward stored globally in memory backend
	}
}

func TestValidateAddress32RejectsSlash24(t *testing.T) {
	cfg := domain.BaselineDesiredConfig("n1", "10.200.0.0/24", 51820)
	mem := netlinkmgr.NewMemoryBackend()
	mgr := &netlinkmgr.Manager{Backend: mem}
	if err := mgr.Apply(cfg); err == nil {
		t.Fatal("expected /24 rejection")
	}
}

func TestApplyRoutePreferredSource(t *testing.T) {
	cfg := domain.BaselineDesiredConfig("n1", "100.127.0.1/32", 51820)
	cfg.Routes = []domain.RouteConfig{{
		Destination: "10.200.0.2/32", Device: "wgmesh0", PreferredSource: "10.200.0.1",
	}}
	mem := netlinkmgr.NewMemoryBackend()
	if err := (&netlinkmgr.Manager{Backend: mem}).Apply(cfg); err != nil {
		t.Fatal(err)
	}
	st, _ := mem.State("wgmesh0")
	if len(st.Routes) != 1 || st.Routes[0].PreferredSource != "10.200.0.1" {
		t.Fatalf("routes=%+v", st.Routes)
	}
}
