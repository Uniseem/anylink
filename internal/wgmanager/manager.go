package wgmanager

import (
	"fmt"
	"net"
	"time"

	"github.com/FengYuchen1314/anylink/internal/domain"
)

// Backend applies WireGuard device configuration.
type Backend interface {
	Apply(cfg DeviceConfig) error
	State(name string) (*DeviceState, error)
}

// Manager applies DesiredConfig WireGuard sections via a Backend.
type Manager struct {
	Backend Backend
}

// ApplyWireGuard configures interface and peers from desired config (§14 / T05).
func (m *Manager) ApplyWireGuard(cfg *domain.DesiredConfig, privateKeyHex string) error {
	if m == nil || m.Backend == nil {
		return fmt.Errorf("wgmanager: nil backend")
	}
	if cfg == nil {
		return fmt.Errorf("wgmanager: nil config")
	}
	priv, err := ParsePrivateKeyHex(privateKeyHex)
	if err != nil {
		return err
	}
	peers, err := buildPeers(cfg.WireGuard.Peers)
	if err != nil {
		return err
	}
	return m.Backend.Apply(DeviceConfig{
		InterfaceName: cfg.WireGuard.InterfaceName,
		PrivateKey:    priv,
		ListenPort:    int(cfg.WireGuard.ListenPort),
		Peers:         peers,
	})
}

// Metrics returns current peer metrics for an interface.
func (m *Manager) Metrics(name string) (*DeviceState, error) {
	if m == nil || m.Backend == nil {
		return nil, fmt.Errorf("wgmanager: nil backend")
	}
	return m.Backend.State(name)
}

func buildPeers(in []domain.WireGuardPeer) ([]PeerConfig, error) {
	out := make([]PeerConfig, 0, len(in))
	for _, p := range in {
		pub, err := ParsePublicKey(p.PublicKey)
		if err != nil {
			return nil, fmt.Errorf("peer %s: %w", p.NodeID, err)
		}
		ep, err := ParseEndpoint(p.Endpoint)
		if err != nil {
			return nil, fmt.Errorf("peer %s endpoint: %w", p.NodeID, err)
		}
		var allowed []net.IPNet
		for _, cidr := range p.AllowedIPs {
			n, err := ParseAllowedIP(cidr)
			if err != nil {
				return nil, fmt.Errorf("peer %s allowed_ip: %w", p.NodeID, err)
			}
			allowed = append(allowed, n)
		}
		var keep time.Duration
		if p.PersistentKeepalive > 0 {
			keep = time.Duration(p.PersistentKeepalive) * time.Second
		}
		out = append(out, PeerConfig{
			PublicKey:           pub,
			Endpoint:            ep,
			PersistentKeepalive: keep,
			AllowedIPs:          allowed,
			ReplaceAllowedIPs:   true,
		})
	}
	return out, nil
}
