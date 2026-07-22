package agent

import (
	"github.com/FengYuchen1314/anylink/internal/domain"
)

// LinkHandshakeReport is sent when agent observes a peer handshake.
type LinkHandshakeReport struct {
	PeerNodeID string `json:"peer_node_id"`
}

// CollectLinkHandshakes returns peer handshake reports from active desired config.
func CollectLinkHandshakes(dataDir string) []LinkHandshakeReport {
	store := NewConfigStore(dataDir)
	ver, err := store.ActiveVersion()
	if err != nil || ver <= 0 {
		return nil
	}
	raw, err := store.LoadVersion(ver)
	if err != nil {
		return nil
	}
	cfg, err := domain.ParseDesiredConfig(raw)
	if err != nil {
		return nil
	}
	var out []LinkHandshakeReport
	seen := map[string]struct{}{}
	for _, p := range cfg.WireGuard.Peers {
		if p.NodeID == "" {
			continue
		}
		if _, ok := seen[p.NodeID]; ok {
			continue
		}
		seen[p.NodeID] = struct{}{}
		out = append(out, LinkHandshakeReport{PeerNodeID: p.NodeID})
	}
	return out
}

// PersistControllerEndpointsFromConfig updates identity.json controller URLs.
func PersistControllerEndpointsFromConfig(dataDir string, raw []byte) error {
	cfg, err := domain.ParseDesiredConfig(raw)
	if err != nil || len(cfg.Controller.Endpoints) == 0 {
		return err
	}
	urls := make([]string, 0, len(cfg.Controller.Endpoints))
	for _, ep := range cfg.Controller.Endpoints {
		if ep.URL != "" {
			urls = append(urls, ep.URL)
		}
	}
	if len(urls) == 0 {
		return nil
	}
	return SaveControllerEndpoints(dataDir, urls)
}
