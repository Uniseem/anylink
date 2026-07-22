package agent

import (
	"fmt"

	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/wgmanager"
)

// WGApplier applies desired WireGuard config through a wgmanager backend.
type WGApplier struct {
	Manager *wgmanager.Manager
}

func (a *WGApplier) ApplyDesired(raw []byte, dataDir string) error {
	if a == nil || a.Manager == nil {
		return fmt.Errorf("agent: wg applier not configured")
	}
	cfg, err := domain.ParseDesiredConfig(raw)
	if err != nil {
		return err
	}
	priv, err := loadWGPrivateKeyHex(dataDir)
	if err != nil {
		return err
	}
	return a.Manager.ApplyWireGuard(cfg, priv)
}

func newDefaultWGApplier() (*WGApplier, error) {
	b, err := wgmanager.NewDefaultBackend()
	if err != nil {
		return nil, err
	}
	return &WGApplier{Manager: &wgmanager.Manager{Backend: b}}, nil
}
