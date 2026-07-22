package compiler

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"sort"
	"strings"

	"github.com/FengYuchen1314/anylink/internal/domain"
)

// NetworkSpec is one active logical network slice for compilation.
type NetworkSpec struct {
	Network domain.LogicalNetwork
	Members []domain.Member
	EdgeIDs []domain.PhysicalLinkID
}

// Input aggregates controller state for a compile pass (T10).
type Input struct {
	Nodes               map[domain.NodeID]domain.Node
	Links               map[domain.PhysicalLinkID]domain.PhysicalLink
	Networks            []NetworkSpec
	ControllerEndpoints []domain.ControllerEndpointRef
	ConfigVersion       int64
}

// Result holds per-node desired configs and simulation traces.
type Result struct {
	Configs map[domain.NodeID]*domain.DesiredConfig
	Traces  []domain.FlowTrace
}

// Compile builds DesiredConfig for every node in input (§10 / §11 / §12).
func Compile(in Input) (*Result, error) {
	if len(in.Nodes) == 0 {
		return &Result{Configs: map[domain.NodeID]*domain.DesiredConfig{}}, nil
	}
	networkViews := make([]networkView, 0, len(in.Networks))
	for _, ns := range in.Networks {
		v, err := buildNetworkView(ns, in.Links, in.Nodes)
		if err != nil {
			return nil, err
		}
		networkViews = append(networkViews, v)
	}
	out := make(map[domain.NodeID]*domain.DesiredConfig, len(in.Nodes))
	for id, node := range in.Nodes {
		cfg, err := compileNode(node, in.Nodes, in.Links, networkViews, in.ControllerEndpoints, in.ConfigVersion)
		if err != nil {
			return nil, err
		}
		out[id] = cfg
	}
	traces := SimulateAllPairs(out, in.Links, networkViews)
	return &Result{Configs: out, Traces: traces}, nil
}

type networkView struct {
	spec       NetworkSpec
	overlay    map[domain.NodeID]string
	adj        map[domain.NodeID][]domain.NodeID
	linkByPair map[string]domain.PhysicalLinkID
	setName    string
}

func buildNetworkView(ns NetworkSpec, links map[domain.PhysicalLinkID]domain.PhysicalLink, nodes map[domain.NodeID]domain.Node) (networkView, error) {
	v := networkView{
		spec:       ns,
		overlay:    map[domain.NodeID]string{},
		adj:        map[domain.NodeID][]domain.NodeID{},
		linkByPair: map[string]domain.PhysicalLinkID{},
		setName:    sanitizeSet("net_" + string(ns.Network.ID)),
	}
	memberSet := map[domain.NodeID]struct{}{}
	for _, m := range ns.Members {
		if !m.IsLive() {
			continue
		}
		if _, ok := nodes[m.NodeID]; !ok {
			return v, fmt.Errorf("compiler: member %s not found", m.NodeID)
		}
		if !strings.HasSuffix(m.OverlayIP, "/32") {
			return v, fmt.Errorf("compiler: overlay must be /32")
		}
		memberSet[m.NodeID] = struct{}{}
		v.overlay[m.NodeID] = m.OverlayIP
	}
	for _, edgeID := range ns.EdgeIDs {
		link, ok := links[edgeID]
		if !ok || !link.State.IsUsableForLogicalNetwork() {
			continue
		}
		if _, ok := memberSet[link.InitiatorNodeID]; !ok {
			continue
		}
		if _, ok := memberSet[link.ListenerNodeID]; !ok {
			continue
		}
		a, b := link.InitiatorNodeID, link.ListenerNodeID
		v.adj[a] = appendUniqueNode(v.adj[a], b)
		v.adj[b] = appendUniqueNode(v.adj[b], a)
		v.linkByPair[pairKey(a, b)] = edgeID
	}
	return v, nil
}

func compileNode(
	node domain.Node,
	nodes map[domain.NodeID]domain.Node,
	links map[domain.PhysicalLinkID]domain.PhysicalLink,
	networks []networkView,
	controller []domain.ControllerEndpointRef,
	version int64,
) (*domain.DesiredConfig, error) {
	peerMap := map[domain.NodeID]*domain.WireGuardPeer{}
	var addresses []string
	if node.TransportIP != "" {
		addresses = append(addresses, node.TransportIP)
	}
	var routes []domain.RouteConfig
	fwSets := map[string][]string{}
	var fwRules []json.RawMessage

	for _, link := range links {
		if !linkParticipates(node.ID, link) {
			continue
		}
		peerID, ok := link.PeerNode(node.ID)
		if !ok {
			continue
		}
		peerNode := ensurePeer(peerMap, peerID, links, node.ID)
		if n, ok := nodes[peerID]; ok {
			addAllowed(peerNode, n.TransportIP)
		}
	}

	for _, nv := range networks {
		overlay, member := nv.overlay[node.ID]
		if !member {
			continue
		}
		addresses = appendUniqueString(addresses, overlay)
		setAddrs := make([]string, 0, len(nv.overlay))
		for _, ip := range nv.overlay {
			setAddrs = append(setAddrs, stripCIDR(ip))
		}
		sort.Strings(setAddrs)
		fwSets[nv.setName] = setAddrs
		rule, _ := json.Marshal(map[string]string{
			"source_set": nv.setName, "destination_set": nv.setName, "action": "accept",
		})
		fwRules = append(fwRules, rule)

		for _, neighbor := range nv.adj[node.ID] {
			peerNode := ensurePeer(peerMap, neighbor, links, node.ID)
			component := componentWithoutEdge(nv.adj, node.ID, neighbor)
			for _, memberID := range component {
				if ip, ok := nv.overlay[memberID]; ok {
					addAllowed(peerNode, ip)
				}
			}
			if n, ok := nodes[neighbor]; ok {
				addAllowed(peerNode, n.TransportIP)
			}
		}
		for memberID, ip := range nv.overlay {
			if memberID == node.ID {
				continue
			}
			routes = append(routes, domain.RouteConfig{
				Destination:     ip,
				Device:          "wgmesh0",
				PreferredSource: stripCIDR(overlay),
			})
		}
	}

	peers := make([]domain.WireGuardPeer, 0, len(peerMap))
	for id, p := range peerMap {
		n, ok := nodes[id]
		if !ok {
			return nil, fmt.Errorf("compiler: peer node %s missing", id)
		}
		p.PublicKey = n.WGPublicKey
		sort.Strings(p.AllowedIPs)
		p.AllowedIPs = dedupeCIDR(p.AllowedIPs)
		peers = append(peers, *p)
	}
	sort.Slice(peers, func(i, j int) bool { return peers[i].NodeID < peers[j].NodeID })
	sort.Strings(addresses)
	addresses = dedupeCIDR(addresses)
	sort.Slice(routes, func(i, j int) bool {
		left := routes[i].Destination + "|" + routes[i].Device + "|" + routes[i].PreferredSource
		right := routes[j].Destination + "|" + routes[j].Device + "|" + routes[j].PreferredSource
		return left < right
	})
	routes = dedupeRoutes(routes)

	cfg := &domain.DesiredConfig{
		SchemaVersion: 1,
		NodeID:        string(node.ID),
		ConfigVersion: version,
		WireGuard: domain.WireGuardConfig{
			InterfaceName: "wgmesh0",
			ListenPort:    node.WGListenPort,
			MTU:           1380,
			Addresses:     addresses,
			Peers:         peers,
		},
		Routes: routes,
		Firewall: domain.FirewallConfig{
			MemberSets:   fwSets,
			ForwardRules: fwRules,
		},
		Controller: domain.ControllerConfig{Endpoints: controller},
	}
	hash, err := HashDesired(cfg)
	if err != nil {
		return nil, err
	}
	cfg.ConfigHash = hash
	return cfg, nil
}

func linkParticipates(node domain.NodeID, link domain.PhysicalLink) bool {
	if !link.State.IsLive() {
		return false
	}
	if link.InitiatorNodeID != node && link.ListenerNodeID != node {
		return false
	}
	switch link.State {
	case domain.LinkReadyUnused, domain.LinkInUse, domain.LinkHandshaking,
		domain.LinkPreparingListener, domain.LinkPreparingInitiator:
		return true
	default:
		return link.State.IsUsableForLogicalNetwork()
	}
}

func ensurePeer(m map[domain.NodeID]*domain.WireGuardPeer, peer domain.NodeID, links map[domain.PhysicalLinkID]domain.PhysicalLink, self domain.NodeID) *domain.WireGuardPeer {
	if p, ok := m[peer]; ok {
		return p
	}
	p := &domain.WireGuardPeer{NodeID: string(peer)}
	for _, link := range links {
		if !link.State.IsLive() {
			continue
		}
		if link.InitiatorNodeID == self && link.ListenerNodeID == peer {
			p.Endpoint = net.JoinHostPort(link.Endpoint.Host, fmt.Sprintf("%d", link.Endpoint.Port))
			p.PersistentKeepalive = int(link.PersistentKeepalive)
		}
		if link.ListenerNodeID == self && link.InitiatorNodeID == peer {
			p.PersistentKeepalive = int(domain.DefaultListenerKeepalive)
		}
	}
	m[peer] = p
	return p
}

func dedupeRoutes(in []domain.RouteConfig) []domain.RouteConfig {
	seen := map[string]struct{}{}
	out := make([]domain.RouteConfig, 0, len(in))
	for _, route := range in {
		key := route.Destination + "|" + route.Device + "|" + route.PreferredSource
		if _, duplicate := seen[key]; duplicate {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, route)
	}
	return out
}

func componentWithoutEdge(adj map[domain.NodeID][]domain.NodeID, removeA, removeB domain.NodeID) []domain.NodeID {
	start := removeB
	seen := map[domain.NodeID]struct{}{start: {}}
	queue := []domain.NodeID{start}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, next := range adj[cur] {
			if cur == removeB && next == removeA {
				continue
			}
			if cur == removeA && next == removeB {
				continue
			}
			if _, ok := seen[next]; ok {
				continue
			}
			seen[next] = struct{}{}
			queue = append(queue, next)
		}
	}
	out := make([]domain.NodeID, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func addAllowed(p *domain.WireGuardPeer, cidr string) {
	if cidr == "" {
		return
	}
	if !strings.Contains(cidr, "/") {
		cidr += "/32"
	}
	p.AllowedIPs = append(p.AllowedIPs, cidr)
}

func stripCIDR(ip string) string {
	if i := strings.Index(ip, "/"); i >= 0 {
		return ip[:i]
	}
	return ip
}

func dedupeCIDR(in []string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, s := range in {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

func appendUniqueString(in []string, v string) []string {
	for _, s := range in {
		if s == v {
			return in
		}
	}
	return append(in, v)
}

func appendUniqueNode(in []domain.NodeID, v domain.NodeID) []domain.NodeID {
	for _, s := range in {
		if s == v {
			return in
		}
	}
	return append(in, v)
}

func pairKey(a, b domain.NodeID) string {
	if a < b {
		return string(a) + "|" + string(b)
	}
	return string(b) + "|" + string(a)
}

func sanitizeSet(s string) string {
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			return r
		}
		return '_'
	}, s)
}

// HashDesired returns sha256:... for canonical config JSON without hash field.
func HashDesired(cfg *domain.DesiredConfig) (string, error) {
	if cfg == nil {
		return "", fmt.Errorf("compiler: nil config")
	}
	clone := *cfg
	clone.ConfigHash = ""
	raw, err := json.Marshal(clone)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// ParseCIDRHost enumerates usable host /32 addresses inside cidr (skips network address).
func ParseCIDRHost(cidr string, skip map[string]struct{}) (string, error) {
	_, ipNet, err := net.ParseCIDR(cidr)
	if err != nil {
		return "", err
	}
	v4 := ipNet.IP.To4()
	if v4 == nil {
		return "", fmt.Errorf("compiler: ipv4 cidr required")
	}
	ip := make(net.IP, len(v4))
	copy(ip, v4)
	mask := ipNet.Mask
	maxIter := 1 << (32 - bitsOnes(ipNet.Mask))
	for n := 0; n < maxIter; n++ {
		for i := len(ip) - 1; i >= 0; i-- {
			ip[i]++
			if ip[i] != 0 {
				break
			}
		}
		if !ipNet.Contains(ip) {
			return "", fmt.Errorf("compiler: address pool exhausted")
		}
		if ip.Equal(ipNet.IP) {
			continue
		}
		if isBroadcast(ip, mask) {
			continue
		}
		host := ip.String()
		if skip != nil {
			if _, used := skip[host]; used {
				continue
			}
		}
		return host + "/32", nil
	}
	return "", fmt.Errorf("compiler: address pool exhausted")
}

func bitsOnes(mask net.IPMask) int {
	n := 0
	for _, b := range mask {
		for b != 0 {
			n += int(b & 1)
			b >>= 1
		}
	}
	return n
}

func isBroadcast(ip net.IP, mask net.IPMask) bool {
	broadcast := make(net.IP, len(ip))
	for i := range ip {
		broadcast[i] = ip[i] | ^mask[i]
	}
	return ip.Equal(broadcast)
}
