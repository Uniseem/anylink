package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/firewallmgr"
	"github.com/FengYuchen1314/anylink/internal/netlinkmgr"
	"github.com/FengYuchen1314/anylink/internal/wgmanager"
)

// ConfigApplier applies desired WireGuard, netlink, and firewall config (T05–T07).
type ConfigApplier struct {
	WireGuard *wgmanager.Manager
	Netlink   *netlinkmgr.Manager
	Firewall  *firewallmgr.Manager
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
	if err := captureOriginalSysctls(dataDir, cfg.WireGuard.InterfaceName); err != nil {
		return err
	}
	if err := a.Netlink.Apply(cfg); err != nil {
		return err
	}
	if a.Firewall != nil {
		if err := a.Firewall.Apply(cfg); err != nil {
			return err
		}
	}
	return nil
}

func captureOriginalSysctls(dataDir, _ string) error {
	if runtime.GOOS != "linux" {
		return nil
	}
	items := []struct {
		name string
		path string
	}{
		{name: "original-ip-forward", path: "/proc/sys/net/ipv4/ip_forward"},
	}
	for _, item := range items {
		dest := filepath.Join(dataDir, "state", item.name)
		if info, err := os.Stat(dest); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
			continue
		}
		raw, err := os.ReadFile(item.path)
		if err != nil {
			return fmt.Errorf("agent: capture sysctl %s: %w", item.path, err)
		}
		value := strings.TrimSpace(string(raw))
		if value == "" {
			return fmt.Errorf("agent: empty sysctl %s", item.path)
		}
		if err := writeAtomic(dest, []byte(value+"\n"), 0o600); err != nil {
			return err
		}
	}
	return nil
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
	fwBE, err := firewallmgr.NewDefaultBackend()
	if err != nil {
		return nil, err
	}
	return &ConfigApplier{
		WireGuard: &wgmanager.Manager{Backend: wgBE},
		Netlink:   &netlinkmgr.Manager{Backend: nlBE},
		Firewall:  &firewallmgr.Manager{Backend: fwBE},
	}, nil
}

// WGApplier is kept as an alias for tests migrating from T05.
type WGApplier = ConfigApplier
