package domain

import (
	"net/netip"
	"strings"

	"github.com/FengYuchen1314/anylink/internal/apperror"
)

// CreatePhysicalLinkInput is the domain input for §8 link creation.
type CreatePhysicalLinkInput struct {
	Name                string
	InitiatorNodeID     NodeID
	ListenerNodeID      NodeID
	Endpoint            Endpoint
	PersistentKeepalive *uint16
	MTU                 *uint16
}

// ValidateCreatePhysicalLink enforces §1.2 / §4 invariants at creation time.
func ValidateCreatePhysicalLink(in CreatePhysicalLinkInput, initiator, listener *Node, liveLinks []PhysicalLink) error {
	if in.InitiatorNodeID == in.ListenerNodeID {
		return codedError{Code: apperror.DuplicateLink, Msg: "initiator and listener must differ"}
	}
	if initiator == nil || listener == nil {
		return codedError{Code: apperror.NodeNotFound, Msg: "node not found"}
	}
	if !initiator.CanCreatePhysicalLink() {
		return codedError{Code: apperror.NodeOffline, Msg: "initiator not available"}
	}
	if !listener.CanCreatePhysicalLink() {
		return codedError{Code: apperror.NodeOffline, Msg: "listener not available"}
	}
	if err := ValidateEndpoint(in.Endpoint); err != nil {
		return err
	}
	pair, err := CanonicalNodePair(in.InitiatorNodeID, in.ListenerNodeID)
	if err != nil {
		return err
	}
	for _, l := range liveLinks {
		if !l.State.IsLive() {
			continue
		}
		k, err := CanonicalNodePair(l.InitiatorNodeID, l.ListenerNodeID)
		if err != nil {
			continue
		}
		if k == pair {
			return codedError{Code: apperror.DuplicateLink, Msg: "live link already exists for node pair"}
		}
	}
	return nil
}

// ValidateRoleImmutable rejects initiator/listener swaps after roles freeze (§1.3).
func ValidateRoleImmutable(existing PhysicalLink, wantInitiator, wantListener NodeID) error {
	if !existing.RolesFrozen() {
		return nil
	}
	if existing.InitiatorNodeID != wantInitiator || existing.ListenerNodeID != wantListener {
		return codedError{Code: apperror.RoleImmutable, Msg: "initiator/listener cannot change"}
	}
	return nil
}

// ValidateEndpointUpdate allows only endpoint host/port changes on live links (§8.7).
func ValidateEndpointUpdate(link PhysicalLink, newEndpoint Endpoint) error {
	if !link.State.IsLive() {
		return codedError{Code: apperror.LinkNotReady, Msg: "link not live"}
	}
	return ValidateEndpoint(newEndpoint)
}

// CIDRsOverlap reports whether two IPv4 prefixes overlap (§4 invariant 15).
func CIDRsOverlap(a, b string) (bool, error) {
	pa, err := netip.ParsePrefix(a)
	if err != nil {
		return false, err
	}
	pb, err := netip.ParsePrefix(b)
	if err != nil {
		return false, err
	}
	return pa.Overlaps(pb), nil
}

// ValidateLogicalNetworkCIDR rejects overlaps with existing live networks.
func ValidateLogicalNetworkCIDR(cidr string, existing []LogicalNetwork) error {
	cidr = strings.TrimSpace(cidr)
	prefix, err := netip.ParsePrefix(cidr)
	if err != nil || !prefix.Addr().Is4() || prefix.Bits() > 30 || prefix.Masked().String() != cidr {
		return codedError{Code: apperror.NetworkCIDROverlap, Msg: "invalid cidr"}
	}
	for _, n := range existing {
		if !n.State.Valid() || n.State.IsTerminal() {
			continue
		}
		overlap, err := CIDRsOverlap(cidr, n.CIDR)
		if err != nil {
			return err
		}
		if overlap {
			return codedError{Code: apperror.NetworkCIDROverlap, Msg: "cidr overlaps " + n.Name}
		}
	}
	return nil
}

// ValidateOverlayIPMustBeHost checks /32 overlay addresses (§5.2).
func ValidateOverlayIPMustBeHost(overlay string, networkCIDR string) error {
	p, err := netip.ParsePrefix(overlay)
	if err != nil {
		return codedError{Code: apperror.AddressPoolExhausted, Msg: "invalid overlay ip"}
	}
	if p.Bits() != 32 {
		return codedError{Code: apperror.AddressPoolExhausted, Msg: "overlay must be /32"}
	}
	np, err := netip.ParsePrefix(networkCIDR)
	if err != nil {
		return err
	}
	if !np.Contains(p.Addr()) {
		return codedError{Code: apperror.AddressPoolExhausted, Msg: "overlay outside network cidr"}
	}
	return nil
}

// ErrCode extracts a WireMesh ERR_* code from domain validation errors.
func ErrCode(err error) string {
	if err == nil {
		return ""
	}
	if ce, ok := err.(codedError); ok {
		return ce.Code
	}
	return apperror.NotImplemented
}
