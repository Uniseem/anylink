package agent

import (
	"fmt"

	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/netlinkmgr"
	"github.com/FengYuchen1314/anylink/internal/wgmanager"
)

// ConfigApplier applies desired WireGuard and netlink config (T05/T06).
type ConfigApplier struct {
	WireGuard *wgmanager.Manager
	Netlink   *netlinkmgr.Manager
}

// ApplyDesired parses and applies a desired config revision.
func (a *ConfigApplier) ApplyDesired(raw []byte, dataDir string) error {
	if a == nil || a.WireGuard == nil || a.Netlink == nil {
		return fmt.Errorf("agent: config applier not configured")
	}
	cfg, err := domain.ParseDesiredConfig(raw)
	if err != nil {
		return err
	}
	priv, err := loadWGPrivateKeyHex(dataDir)
	if err != nil {
		return err
	}
	if err := a.WireGuard.ApplyWireGuard(cfg, priv); err != nil {
		return err
	}
	return a.Netlink.Apply(cfg)
}

func newDefaultConfigApplier() (*ConfigApplier, error) {
	wgBE, err := wgmanager.NewDefaultBackend()
	if err != nil {
		return nil, err
	}
	nlBE, err := netlinkmgr.NewDefaultBackend()
	if err != nil {
		return nil, err
	}
	return &ConfigApplier{
		WireGuard: &wgmanager.Manager{Backend: wgBE},
		Netlink:   &netlinkmgr.Manager{Backend: nlBE},
	}, nil
}

// WGApplier is kept as an alias for tests migrating from T05.
type WGApplier = ConfigApplier

func newDefaultWGApplier() (*ConfigApplier, error) {
	return newDefaultConfigApplier()
}
