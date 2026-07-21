// Package acl compiles exact ingress ACLs from all-pairs flow traces (T09 / §7).
package acl

import (
	"net/netip"
	"sort"

	"anylink/internal/route/model"
	"anylink/internal/route/simulator"
)

type Node struct {
	ID      model.NodeID
	Overlay netip.Addr
}

type Link struct {
	ID        model.LinkID
	Listener  model.NodeID
	Initiator model.NodeID
}

type Network struct {
	Nodes []Node
	Links []Link
}

// IngressACL is the exact allow-sources set for a listener on one link (§7.2).
type IngressACL struct {
	LinkID       model.LinkID
	AllowSources []netip.Addr
}

// CompileExact derives per-link allow lists: initiator→listener direction only.
// A source overlay is allowed on a link if some delivered all-pairs flow traverses
// that link with the initiator as the sending endpoint toward the listener.
func CompileExact(net Network, view model.RoutingView) map[model.LinkID]IngressACL {
	graph, _ := view.(model.LinkGraph)
	byID := map[model.NodeID]Node{}
	for _, n := range net.Nodes {
		byID[n.ID] = n
	}
	linkByID := map[model.LinkID]Link{}
	for _, l := range net.Links {
		linkByID[l.ID] = l
	}
	allowed := map[model.LinkID]map[netip.Addr]struct{}{}
	for _, l := range net.Links {
		allowed[l.ID] = map[netip.Addr]struct{}{}
	}

	var ids []model.NodeID
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	for _, s := range ids {
		for _, d := range ids {
			if s == d {
				continue
			}
			tr := simulator.SimulateFlow(view, s, d)
			if tr.Result != simulator.FlowDelivered {
				continue
			}
			for i := 0; i+1 < len(tr.Hops); i++ {
				hop := tr.Hops[i]
				if hop.Decision.Kind != model.DecisionForward {
					continue
				}
				linkID := hop.Decision.LinkID
				l, ok := linkByID[linkID]
				if !ok || graph == nil {
					continue
				}
				next, ok := graph.RemoteNode(hop.NodeID, linkID)
				if !ok {
					continue
				}
				// initiator -> listener: sending node is initiator, next is listener
				if hop.NodeID == l.Initiator && next == l.Listener {
					srcOverlay := byID[s].Overlay
					allowed[linkID][srcOverlay] = struct{}{}
				}
			}
		}
	}

	out := map[model.LinkID]IngressACL{}
	for id, set := range allowed {
		var srcs []netip.Addr
		for a := range set {
			srcs = append(srcs, a)
		}
		sort.Slice(srcs, func(i, j int) bool { return srcs[i].String() < srcs[j].String() })
		out[id] = IngressACL{LinkID: id, AllowSources: srcs}
	}
	return out
}
