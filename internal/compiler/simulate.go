package compiler

import (
	"fmt"
	"strings"

	"github.com/FengYuchen1314/anylink/internal/domain"
)

// SimulateAllPairs runs overlay reachability simulation for every ordered member pair (§10.4).
func SimulateAllPairs(configs map[domain.NodeID]*domain.DesiredConfig, links map[domain.PhysicalLinkID]domain.PhysicalLink, networks []networkView) []domain.FlowTrace {
	var traces []domain.FlowTrace
	for _, nv := range networks {
		members := make([]domain.NodeID, 0, len(nv.overlay))
		for id := range nv.overlay {
			members = append(members, id)
		}
		for _, src := range members {
			for _, dst := range members {
				if src == dst {
					continue
				}
				traces = append(traces, simulatePair(src, dst, nv, configs, links))
			}
		}
	}
	return traces
}

func simulatePair(src, dst domain.NodeID, nv networkView, configs map[domain.NodeID]*domain.DesiredConfig, links map[domain.PhysicalLinkID]domain.PhysicalLink) domain.FlowTrace {
	srcIP := nv.overlay[src]
	dstIP := nv.overlay[dst]
	trace := domain.FlowTrace{Source: srcIP, Destination: dstIP}
	cur := src
	visited := map[domain.NodeID]struct{}{src: {}}
	for hop := 0; hop < len(nv.overlay)+1; hop++ {
		if cur == dst {
			trace.Delivered = true
			return trace
		}
		next, linkID, ok := nextHop(cur, dst, nv)
		if !ok {
			trace.DropReason = "no path"
			return trace
		}
		if _, loop := visited[next]; loop {
			trace.Loop = true
			trace.DropReason = "loop"
			return trace
		}
		visited[next] = struct{}{}
		cfg := configs[cur]
		if cfg == nil {
			trace.DropReason = "missing config"
			return trace
		}
		if !peerAllows(cfg, next, dstIP) {
			trace.DropReason = "destination not in peer allowed_ips"
			return trace
		}
		nextCfg := configs[next]
		if nextCfg == nil {
			trace.DropReason = "missing next config"
			return trace
		}
		if !peerAllowsInbound(nextCfg, cur, srcIP) {
			trace.DropReason = "inbound source not allowed"
			return trace
		}
		link := links[linkID]
		if !link.State.IsUsableForLogicalNetwork() {
			trace.DropReason = "link not active"
			return trace
		}
		trace.Hops = append(trace.Hops, domain.Hop{
			NodeID: string(cur), NextNodeID: string(next), LinkID: string(linkID),
		})
		cur = next
	}
	trace.DropReason = "max hops exceeded"
	return trace
}

func nextHop(cur, dst domain.NodeID, nv networkView) (domain.NodeID, domain.PhysicalLinkID, bool) {
	parent := map[domain.NodeID]domain.NodeID{}
	queue := []domain.NodeID{cur}
	seen := map[domain.NodeID]struct{}{cur: {}}
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		if n == dst {
			break
		}
		for _, nb := range nv.adj[n] {
			if _, ok := seen[nb]; ok {
				continue
			}
			seen[nb] = struct{}{}
			parent[nb] = n
			queue = append(queue, nb)
		}
	}
	if cur == dst {
		return cur, "", true
	}
	if _, ok := parent[dst]; !ok {
		return "", "", false
	}
	step := dst
	for parent[step] != cur {
		step = parent[step]
	}
	linkID := nv.linkByPair[pairKey(cur, step)]
	return step, linkID, true
}

func peerAllows(cfg *domain.DesiredConfig, peer domain.NodeID, dstCIDR string) bool {
	dstHost := stripCIDR(dstCIDR)
	for _, p := range cfg.WireGuard.Peers {
		if p.NodeID != string(peer) {
			continue
		}
		for _, cidr := range p.AllowedIPs {
			if cidr == dstCIDR || stripCIDR(cidr) == dstHost {
				return true
			}
		}
		return false
	}
	return false
}

func peerAllowsInbound(cfg *domain.DesiredConfig, from domain.NodeID, srcCIDR string) bool {
	srcHost := stripCIDR(srcCIDR)
	for _, p := range cfg.WireGuard.Peers {
		if p.NodeID != string(from) {
			continue
		}
		for _, cidr := range p.AllowedIPs {
			if cidr == srcCIDR || strings.HasPrefix(cidr, srcHost) {
				return true
			}
		}
		return false
	}
	return false
}

// ValidateTraces returns error when any trace failed delivery.
func ValidateTraces(traces []domain.FlowTrace) error {
	for _, t := range traces {
		if !t.Delivered {
			return fmt.Errorf("compiler: undelivered flow %s -> %s: %s", t.Source, t.Destination, t.DropReason)
		}
	}
	return nil
}
