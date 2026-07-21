// Package simulator walks end-to-end paths using the unique resolver (T05 / §6.7–§6.8).
package simulator

import (
	"anylink/internal/route/model"
	"anylink/internal/route/resolver"
)

type FlowResult uint8

const (
	FlowDelivered FlowResult = iota
	FlowLoop
	FlowDrop
	FlowMaxHops
	FlowUnknownNode
	FlowBadLocal
)

// FlowHop records one visited node and the decision taken there.
type FlowHop struct {
	NodeID   model.NodeID
	Decision model.RouteDecision
}

// FlowTrace is the deterministic simulation result (§6.7).
type FlowTrace struct {
	Source      model.NodeID
	Destination model.NodeID
	Hops        []FlowHop
	Result      FlowResult
	LoopNode    model.NodeID
	DropReason  model.DropReason
}

// SimulateFlow walks from source to destination using ResolveNextHop only.
func SimulateFlow(view model.RoutingView, source, destination model.NodeID) FlowTrace {
	tr := FlowTrace{Source: source, Destination: destination}
	if view == nil {
		tr.Result = FlowUnknownNode
		tr.DropReason = model.DropNoRoute
		return tr
	}
	graph, ok := view.(model.LinkGraph)
	if !ok {
		tr.Result = FlowUnknownNode
		tr.DropReason = model.DropInvalidNextHop
		return tr
	}
	srcNode, ok := view.Node(source)
	if !ok || srcNode == nil {
		tr.Result = FlowUnknownNode
		tr.DropReason = model.DropNoRoute
		return tr
	}
	dstNode, ok := view.Node(destination)
	if !ok || dstNode == nil {
		tr.Result = FlowUnknownNode
		tr.DropReason = model.DropNoRoute
		return tr
	}
	src := srcNode.Overlay
	dst := dstNode.Overlay
	n := view.NodeCount()
	maxHops := 2 * n
	if maxHops < 32 {
		maxHops = 32
	}

	seen := make(map[model.NodeID]struct{}, maxHops)
	cur := source
	for hop := 0; hop < maxHops; hop++ {
		if _, again := seen[cur]; again {
			tr.Result = FlowLoop
			tr.LoopNode = cur
			return tr
		}
		seen[cur] = struct{}{}

		dec := resolver.ResolveNextHop(view, cur, src, dst)
		tr.Hops = append(tr.Hops, FlowHop{NodeID: cur, Decision: dec})

		switch dec.Kind {
		case model.DecisionLocal:
			if cur == destination {
				tr.Result = FlowDelivered
				return tr
			}
			tr.Result = FlowBadLocal
			tr.DropReason = model.DropNoRoute
			return tr
		case model.DecisionDrop:
			tr.Result = FlowDrop
			tr.DropReason = dec.Reason
			return tr
		case model.DecisionForward:
			next, ok := graph.RemoteNode(cur, dec.LinkID)
			if !ok {
				tr.Result = FlowDrop
				tr.DropReason = model.DropInvalidNextHop
				return tr
			}
			cur = next
		default:
			tr.Result = FlowDrop
			tr.DropReason = model.DropNoRoute
			return tr
		}
	}
	tr.Result = FlowMaxHops
	return tr
}
