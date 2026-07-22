package controlserver

import (
	"context"
	"time"

	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/operation"
	"github.com/FengYuchen1314/anylink/internal/storage/repository"
)

// LinkLifecycle drives physical link state transitions (T08).
type LinkLifecycle struct {
	Store *repository.Store
}

func (lc *LinkLifecycle) OnOperationSucceeded(ctx context.Context, op *domain.Operation) {
	if lc == nil || lc.Store == nil || op == nil {
		return
	}
	meta := operation.ParseRequestMeta(op.RequestJSON)
	switch op.Type {
	case domain.OpTypeCreatePhysicalLink:
		linkID := domain.PhysicalLinkID(meta.PhysicalLinkID)
		if linkID != "" {
			_ = lc.Store.UpdatePhysicalLinkState(ctx, nil, linkID, domain.LinkHandshaking)
		}
	case domain.OpTypeUpdateLinkEndpoint:
		linkID := domain.PhysicalLinkID(meta.PhysicalLinkID)
		if linkID == "" {
			return
		}
		restore := domain.PhysicalLinkState(meta.PreviousLinkState)
		if restore != domain.LinkReadyUnused && restore != domain.LinkInUse {
			restore = domain.LinkReadyUnused
			if inUse, err := lc.Store.LinkReferencedByNetwork(ctx, linkID); err == nil && inUse {
				restore = domain.LinkInUse
			}
		}
		_ = lc.Store.UpdatePhysicalLinkState(ctx, nil, linkID, restore)
	case domain.OpTypeDeletePhysicalLink:
		linkID := domain.PhysicalLinkID(meta.PhysicalLinkID)
		if linkID == "" {
			return
		}
		now := time.Now().UTC()
		_ = lc.Store.ClearLinkHandshakeAcks(ctx, nil, linkID)
		_ = lc.Store.SoftDeletePhysicalLink(ctx, nil, linkID, now)
	case domain.OpTypeActivateLogicalNet:
		netID := domain.LogicalNetworkID(meta.LogicalNetworkID)
		if netID != "" {
			_ = lc.MarkNetworkLinksInUse(ctx, netID)
			_ = lc.Store.UpdateLogicalNetworkState(ctx, nil, netID, domain.NetworkActive)
		}
	case domain.OpTypeRetireControllerEP:
		epID := domain.ControllerEndpointID(meta.ControllerEndpointID)
		if epID != "" {
			_ = lc.Store.SetControllerEndpointState(ctx, epID, domain.EndpointRetired)
		}
	}
}

func (lc *LinkLifecycle) OnParticipantPrepared(ctx context.Context, op *domain.Operation, nodeID domain.NodeID) {
	if lc == nil || lc.Store == nil || op == nil || op.Type != domain.OpTypeCreatePhysicalLink {
		return
	}
	meta := operation.ParseRequestMeta(op.RequestJSON)
	linkID := domain.PhysicalLinkID(meta.PhysicalLinkID)
	if linkID == "" {
		return
	}
	link, err := lc.Store.GetPhysicalLink(ctx, linkID)
	if err != nil {
		return
	}
	if link.State == domain.LinkPreparingListener && nodeID == link.ListenerNodeID {
		_ = lc.Store.UpdatePhysicalLinkState(ctx, nil, linkID, domain.LinkPreparingInitiator)
	}
}

func (lc *LinkLifecycle) RecordPeerHandshake(ctx context.Context, nodeID domain.NodeID, peerNodeID domain.NodeID, at time.Time) error {
	links, err := lc.Store.ListLivePhysicalLinks(ctx)
	if err != nil {
		return err
	}
	for _, l := range links {
		if l.State != domain.LinkHandshaking {
			continue
		}
		if (l.InitiatorNodeID == nodeID && l.ListenerNodeID == peerNodeID) ||
			(l.ListenerNodeID == nodeID && l.InitiatorNodeID == peerNodeID) {
			return lc.RecordHandshake(ctx, l.ID, nodeID, at)
		}
	}
	return nil
}

func (lc *LinkLifecycle) RecordHandshake(ctx context.Context, linkID domain.PhysicalLinkID, nodeID domain.NodeID, at time.Time) error {
	if err := lc.Store.RecordLinkHandshakeAck(ctx, linkID, nodeID, at); err != nil {
		return err
	}
	link, err := lc.Store.GetPhysicalLink(ctx, linkID)
	if err != nil {
		return err
	}
	if link.State != domain.LinkHandshaking {
		return nil
	}
	acks, err := lc.Store.LinkHandshakeAcks(ctx, linkID)
	if err != nil {
		return err
	}
	if _, ok := acks[link.InitiatorNodeID]; !ok {
		return nil
	}
	if _, ok := acks[link.ListenerNodeID]; !ok {
		return nil
	}
	latest := at
	for _, t := range acks {
		if t.After(latest) {
			latest = t
		}
	}
	_ = lc.Store.UpdatePhysicalLinkLastHandshake(ctx, nil, linkID, latest)
	return lc.Store.UpdatePhysicalLinkState(ctx, nil, linkID, domain.LinkReadyUnused)
}

func (lc *LinkLifecycle) MarkNetworkLinksInUse(ctx context.Context, netID domain.LogicalNetworkID) error {
	edges, err := lc.Store.ListLiveEdges(ctx, netID)
	if err != nil {
		return err
	}
	for _, e := range edges {
		link, err := lc.Store.GetPhysicalLink(ctx, e.PhysicalLinkID)
		if err != nil {
			continue
		}
		if link.State == domain.LinkReadyUnused {
			_ = lc.Store.UpdatePhysicalLinkState(ctx, nil, e.PhysicalLinkID, domain.LinkInUse)
		}
	}
	return nil
}
