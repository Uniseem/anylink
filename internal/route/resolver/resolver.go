// Package resolver is the unique next-hop implementation for Anylink (T05 / §6.4–§6.6).
package resolver

import (
	"net/netip"

	"anylink/internal/route/model"
)

// ResolveNextHop applies the mandatory FIB lookup order (§6.4).
// It is pure: no clock, network, randomness, or logging side effects.
func ResolveNextHop(view model.RoutingView, current model.NodeID, src, dst netip.Addr) model.RouteDecision {
	if view == nil {
		return drop(model.DropNoRoute)
	}
	cidr := view.OverlayCIDR()
	if !src.IsValid() || !dst.IsValid() || !cidr.Contains(src) || !cidr.Contains(dst) {
		return drop(model.DropNonOverlay)
	}
	node, ok := view.Node(current)
	if !ok || node == nil || node.FIB == nil {
		return drop(model.DropNoRoute)
	}
	fib := node.FIB
	if dst == fib.SelfOverlay {
		return model.RouteDecision{Kind: model.DecisionLocal, Match: model.MatchLocal}
	}
	if e, ok := fib.Exact[[2]netip.Addr{src, dst}]; ok {
		return forwardOrInvalid(fib, e.ViaLink, e.PolicyID, model.MatchExactPolicy)
	}
	if s, ok := fib.Subtree[dst]; ok {
		return forwardOrInvalid(fib, s.ViaLink, 0, model.MatchSubtree)
	}
	if fib.DefaultParent != nil {
		return forwardOrInvalid(fib, *fib.DefaultParent, 0, model.MatchDefaultParent)
	}
	return drop(model.DropNoRoute)
}

func forwardOrInvalid(fib *model.ImmutableFIB, link model.LinkID, policy model.PolicyID, match string) model.RouteDecision {
	if !fib.HasPeer(link) {
		return drop(model.DropInvalidNextHop)
	}
	return model.RouteDecision{
		Kind:     model.DecisionForward,
		LinkID:   link,
		PolicyID: policy,
		Match:    match,
	}
}

func drop(reason model.DropReason) model.RouteDecision {
	return model.RouteDecision{Kind: model.DecisionDrop, Reason: reason}
}
