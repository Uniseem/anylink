package netlinkmgr

import (
	"fmt"

	"github.com/FengYuchen1314/anylink/internal/domain"
)

// Backend applies link, address, route, and sysctl intent.
type Backend interface {
	Apply(intent NetlinkIntent) error
	State(linkName string) (*LinkState, error)
}

// Manager applies DesiredConfig networking slices (T06).
type Manager struct {
	Backend Backend
}

// Apply configures addresses, routes, and sysctl from desired config.
func (m *Manager) Apply(cfg *domain.DesiredConfig) error {
	if m == nil || m.Backend == nil {
		return fmt.Errorf("netlinkmgr: nil backend")
	}
	if cfg == nil {
		return fmt.Errorf("netlinkmgr: nil config")
	}
	intent, err := intentFromDesired(cfg)
	if err != nil {
		return err
	}
	return m.Backend.Apply(intent)
}

func intentFromDesired(cfg *domain.DesiredConfig) (NetlinkIntent, error) {
	iface := cfg.WireGuard.InterfaceName
	intent := NetlinkIntent{
		Link: LinkSpec{Name: iface, MTU: cfg.WireGuard.MTU},
		Sysctl: []SysctlSpec{
			{Key: "net.ipv4.ip_forward", Value: "1"},
			{Key: "net.ipv4.conf." + iface + ".rp_filter", Value: "0"},
		},
	}
	for _, a := range cfg.WireGuard.Addresses {
		if err := ValidateAddress32(a); err != nil {
			return NetlinkIntent{}, fmt.Errorf("wireguard address: %w", err)
		}
		intent.Addresses = append(intent.Addresses, AddressSpec{Interface: iface, Prefix: a})
	}
	for _, r := range cfg.Routes {
		dev := r.Device
		if dev == "" {
			dev = iface
		}
		intent.Routes = append(intent.Routes, RouteSpec{
			Destination: r.Destination, Device: dev, PreferredSource: r.PreferredSource,
		})
	}
	return intent, nil
}
