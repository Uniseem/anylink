package wgmanager

import (
	"fmt"
	"net"
	"sync"
	"time"
)

// MemoryBackend is an in-memory WireGuard backend for tests.
type MemoryBackend struct {
	mu      sync.Mutex
	devices map[string]DeviceConfig
	stats   map[string]map[string]PeerMetrics
}

func NewMemoryBackend() *MemoryBackend {
	return &MemoryBackend{
		devices: map[string]DeviceConfig{},
		stats:   map[string]map[string]PeerMetrics{},
	}
}

func (m *MemoryBackend) Apply(cfg DeviceConfig) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if cfg.InterfaceName == "" {
		return fmt.Errorf("wgmanager: interface name required")
	}
	m.devices[cfg.InterfaceName] = cfg
	byPeer := map[string]PeerMetrics{}
	for _, p := range cfg.Peers {
		pm := PeerMetrics{
			PublicKey:    p.PublicKey.String(),
			AllowedIPs:   allowedStrings(p.AllowedIPs),
			PersistentKA: int(p.PersistentKeepalive / time.Second),
		}
		if p.Endpoint != nil {
			pm.Endpoint = p.Endpoint.String()
		}
		byPeer[p.PublicKey.String()] = pm
	}
	m.stats[cfg.InterfaceName] = byPeer
	return nil
}

func (m *MemoryBackend) State(name string) (*DeviceState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg, ok := m.devices[name]
	if !ok {
		return nil, fmt.Errorf("wgmanager: device %q not found", name)
	}
	peers := make([]PeerMetrics, 0, len(cfg.Peers))
	for _, p := range cfg.Peers {
		pm := m.stats[name][p.PublicKey.String()]
		peers = append(peers, pm)
	}
	return &DeviceState{
		InterfaceName: name,
		ListenPort:    uint16(cfg.ListenPort),
		Peers:         peers,
	}, nil
}

func allowedStrings(nets []net.IPNet) []string {
	out := make([]string, 0, len(nets))
	for _, n := range nets {
		out = append(out, n.String())
	}
	return out
}
