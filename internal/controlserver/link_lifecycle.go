package controlserver

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/operation"
	"github.com/FengYuchen1314/anylink/internal/storage/repository"
)

// LinkLifecycle drives physical link state transitions (T08).
type LinkLifecycle struct {
	Store   *repository.Store
	DataDir string
}

// OnOperationRolledBack restores the desired-domain mutation that preceded a
// failed distributed configuration operation. Without this, the database and
// agents permanently disagree after a rollback.
func (lc *LinkLifecycle) OnOperationRolledBack(ctx context.Context, op *domain.Operation) {
	if lc == nil || lc.Store == nil || op == nil {
		return
	}
	meta := operation.ParseRequestMeta(op.RequestJSON)
	switch op.Type {
	case domain.OpTypeCreatePhysicalLink:
		_ = lc.Store.UpdatePhysicalLinkState(ctx, nil, domain.PhysicalLinkID(meta.PhysicalLinkID), domain.LinkDraft)
	case domain.OpTypeUpdateLinkEndpoint:
		linkID := domain.PhysicalLinkID(meta.PhysicalLinkID)
		previousState := domain.PhysicalLinkState(meta.PreviousLinkState)
		if linkID != "" && meta.PreviousEndpointHost != "" && meta.PreviousEndpointPort > 0 && previousState.Valid() {
			_ = lc.Store.UpdatePhysicalLinkEndpoint(ctx, nil, linkID, domain.Endpoint{Host: meta.PreviousEndpointHost, Port: meta.PreviousEndpointPort})
			_ = lc.Store.UpdatePhysicalLinkState(ctx, nil, linkID, previousState)
		}
	case domain.OpTypeDeletePhysicalLink:
		previousState := domain.PhysicalLinkState(meta.PreviousLinkState)
		if meta.PhysicalLinkID != "" && previousState.Valid() {
			_ = lc.Store.UpdatePhysicalLinkState(ctx, nil, domain.PhysicalLinkID(meta.PhysicalLinkID), previousState)
		}
	case domain.OpTypeActivateLogicalNet:
		previousState := domain.LogicalNetworkState(meta.PreviousNetworkState)
		if meta.LogicalNetworkID != "" && previousState.Valid() {
			_ = lc.Store.UpdateLogicalNetworkState(ctx, nil, domain.LogicalNetworkID(meta.LogicalNetworkID), previousState)
		}
	case domain.OpTypeDeleteLogicalNet:
		previousState := domain.LogicalNetworkState(meta.PreviousNetworkState)
		if meta.LogicalNetworkID != "" && previousState.Valid() {
			_ = lc.Store.RestoreLogicalNetwork(ctx, nil, domain.LogicalNetworkID(meta.LogicalNetworkID), previousState)
		}
	case domain.OpTypeAddLeaf:
		if meta.LogicalNetworkID != "" && meta.NodeID != "" {
			_ = lc.Store.RemoveNetworkMember(ctx, domain.LogicalNetworkID(meta.LogicalNetworkID), domain.NodeID(meta.NodeID), time.Now().UTC())
		}
	case domain.OpTypeRemoveLeaf:
		if meta.LogicalNetworkID != "" && meta.NodeID != "" && meta.PhysicalLinkID != "" {
			_ = lc.Store.RestoreNetworkMember(ctx, domain.LogicalNetworkID(meta.LogicalNetworkID), domain.NodeID(meta.NodeID), domain.PhysicalLinkID(meta.PhysicalLinkID))
		}
	case domain.OpTypePromoteControllerEP, domain.OpTypeRetireControllerEP:
		states := make(map[domain.ControllerEndpointID]domain.ControllerEndpointState, len(meta.PreviousControllerEndpointStates))
		for id, state := range meta.PreviousControllerEndpointStates {
			parsed, err := domain.ParseControllerEndpointState(state)
			if err == nil {
				states[domain.ControllerEndpointID(id)] = parsed
			}
		}
		if len(states) > 0 {
			_ = lc.Store.RestoreControllerEndpointStates(ctx, states)
			lc.syncPrimaryIdentity(ctx)
		}
	}
}

func (lc *LinkLifecycle) syncPrimaryIdentity(ctx context.Context) {
	if lc.DataDir == "" {
		return
	}
	endpoints, err := lc.Store.ListControllerEndpoints(ctx)
	if err != nil {
		return
	}
	for _, endpoint := range endpoints {
		if endpoint.State != domain.EndpointActivePrimary {
			continue
		}
		path := filepath.Join(lc.DataDir, "identity", "identity.json")
		raw, err := os.ReadFile(path)
		if err != nil {
			return
		}
		updated, err := identityWithPrimaryEndpoint(raw, &endpoint)
		if err != nil {
			return
		}
		_ = writeServerFileAtomic(path, updated, 0o600)
		return
	}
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
	case domain.OpTypeDeleteLogicalNet:
		netID := domain.LogicalNetworkID(meta.LogicalNetworkID)
		if netID != "" {
			lc.finalizeNetworkDelete(ctx, netID)
		}
	case domain.OpTypeAddLeaf:
		linkID := domain.PhysicalLinkID(meta.PhysicalLinkID)
		if linkID != "" {
			link, err := lc.Store.GetPhysicalLink(ctx, linkID)
			if err == nil && link.State == domain.LinkReadyUnused {
				_ = lc.Store.UpdatePhysicalLinkState(ctx, nil, linkID, domain.LinkInUse)
			}
		}
	case domain.OpTypeRemoveLeaf:
		linkID := domain.PhysicalLinkID(meta.PhysicalLinkID)
		if linkID != "" {
			lc.releaseLinkIfUnused(ctx, linkID)
		}
	case domain.OpTypeRetireControllerEP:
		epID := domain.ControllerEndpointID(meta.ControllerEndpointID)
		if epID != "" {
			_ = lc.Store.SetControllerEndpointState(ctx, epID, domain.EndpointRetired)
		}
	}
}

func (lc *LinkLifecycle) releaseLinkIfUnused(ctx context.Context, linkID domain.PhysicalLinkID) {
	referenced, err := lc.Store.LinkReferencedByNetwork(ctx, linkID)
	if err != nil || referenced {
		return
	}
	link, err := lc.Store.GetPhysicalLink(ctx, linkID)
	if err == nil && link.State == domain.LinkInUse {
		_ = lc.Store.UpdatePhysicalLinkState(ctx, nil, linkID, domain.LinkReadyUnused)
	}
}

func (lc *LinkLifecycle) finalizeNetworkDelete(ctx context.Context, netID domain.LogicalNetworkID) {
	linkIDs, err := lc.Store.FinalizeLogicalNetworkDelete(ctx, netID, time.Now().UTC())
	if err != nil {
		return
	}
	for _, linkID := range linkIDs {
		lc.releaseLinkIfUnused(ctx, linkID)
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
