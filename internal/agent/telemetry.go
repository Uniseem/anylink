package agent

import (
	"strings"
	"time"

	"github.com/FengYuchen1314/anylink/internal/domain"
)

const handshakeFreshness = 3 * time.Minute

// LinkHandshakeReport is sent only when a live WireGuard handshake is observed.
type LinkHandshakeReport struct {
	PeerNodeID string `json:"peer_node_id"`
}

// CollectLinkHandshakes reports peers with a fresh LastHandshake from wg metrics,
// mapped to node IDs via the active desired config public keys.
func CollectLinkHandshakes(dataDir string, applier *ConfigApplier) []LinkHandshakeReport {
	if applier == nil || applier.WireGuard == nil {
		return nil
	}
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
	iface := cfg.WireGuard.InterfaceName
	if iface == "" {
		iface = "wgmesh0"
	}
	st, err := applier.WireGuard.Metrics(iface)
	if err != nil || st == nil {
		return nil
	}
	pubToNode := map[string]string{}
	for _, p := range cfg.WireGuard.Peers {
		if p.PublicKey == "" || p.NodeID == "" {
			continue
		}
		pubToNode[strings.TrimSpace(p.PublicKey)] = p.NodeID
	}
	now := time.Now().UTC()
	var out []LinkHandshakeReport
	seen := map[string]struct{}{}
	for _, pm := range st.Peers {
		if pm.LastHandshake == nil {
			continue
		}
		if now.Sub(pm.LastHandshake.UTC()) > handshakeFreshness {
			continue
		}
		nodeID, ok := pubToNode[strings.TrimSpace(pm.PublicKey)]
		if !ok || nodeID == "" {
			continue
		}
		if _, dup := seen[nodeID]; dup {
			continue
		}
		seen[nodeID] = struct{}{}
		out = append(out, LinkHandshakeReport{PeerNodeID: nodeID})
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
