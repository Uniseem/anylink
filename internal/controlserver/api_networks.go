package controlserver

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/FengYuchen1314/anylink/internal/apperror"
	"github.com/FengYuchen1314/anylink/internal/compiler"
	"github.com/FengYuchen1314/anylink/internal/domain"
)

func (s *Server) handleListLogicalNetworks(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	nets, err := s.cfg.Store.ListLogicalNetworks(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logical_networks": nets})
}

func (s *Server) handleGetLogicalNetwork(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id := domain.LogicalNetworkID(r.PathValue("id"))
	net, err := s.cfg.Store.GetLogicalNetwork(r.Context(), id)
	if err != nil {
		writeAPIError(w, errNotFound("network not found"))
		return
	}
	members, err := s.cfg.Store.ListLiveMembers(r.Context(), id)
	if err != nil {
		fmt.Fprintln(os.Stderr, "controlserver: ListLiveMembers:", err)
	}
	edges, err := s.cfg.Store.ListLiveEdges(r.Context(), id)
	if err != nil {
		fmt.Fprintln(os.Stderr, "controlserver: ListLiveEdges:", err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"network": net, "members": members, "edges": edges})
}

func (s *Server) handleCreateLogicalNetwork(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req struct {
		Name            string   `json:"name"`
		CIDR            string   `json:"cidr"`
		DisplayColor    string   `json:"display_color"`
		Description     string   `json:"description"`
		MemberNodeIDs   []string `json:"member_node_ids"`
		PhysicalLinkIDs []string `json:"physical_link_ids"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeAPIError(w, errBadRequest("ERR_BAD_REQUEST", "bad json"))
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.CIDR = strings.TrimSpace(req.CIDR)
	req.DisplayColor = strings.TrimSpace(req.DisplayColor)
	if req.DisplayColor == "" {
		req.DisplayColor = "#3366cc"
	}
	if req.Name == "" || len(req.Name) > 128 || len(req.Description) > 4096 || !validHexColor(req.DisplayColor) ||
		len(req.MemberNodeIDs) > 4096 || len(req.PhysicalLinkIDs) > 4096 {
		writeAPIError(w, errBadRequest("ERR_BAD_REQUEST", "invalid network metadata"))
		return
	}
	ctx := r.Context()
	nets, err := s.cfg.Store.ListLogicalNetworks(ctx)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := domain.ValidateLogicalNetworkCIDR(req.CIDR, nets); err != nil {
		writeAPIError(w, errConflict(domain.ErrCode(err), err.Error()))
		return
	}
	memberIDs := make([]domain.NodeID, 0, len(req.MemberNodeIDs))
	memberSet := map[domain.NodeID]struct{}{}
	for _, raw := range req.MemberNodeIDs {
		id := domain.NodeID(strings.TrimSpace(raw))
		if id == "" {
			writeAPIError(w, errBadRequest("ERR_BAD_REQUEST", "member node id required"))
			return
		}
		if _, duplicate := memberSet[id]; duplicate {
			writeAPIError(w, errBadRequest("ERR_BAD_REQUEST", "duplicate member node"))
			return
		}
		node, err := s.cfg.Store.GetNode(ctx, id)
		if err != nil || !node.State.IsLive() {
			writeAPIError(w, errBadRequest("ERR_BAD_REQUEST", "member node not found or unavailable"))
			return
		}
		memberIDs = append(memberIDs, id)
		memberSet[id] = struct{}{}
	}
	links, err := s.cfg.Store.ListLivePhysicalLinks(ctx)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	selected := make([]domain.PhysicalLinkID, len(req.PhysicalLinkIDs))
	selectedSet := make(map[domain.PhysicalLinkID]struct{}, len(req.PhysicalLinkIDs))
	for i, raw := range req.PhysicalLinkIDs {
		selected[i] = domain.PhysicalLinkID(strings.TrimSpace(raw))
		if selected[i] == "" {
			writeAPIError(w, errBadRequest("ERR_BAD_REQUEST", "physical link id required"))
			return
		}
		if _, duplicate := selectedSet[selected[i]]; duplicate {
			writeAPIError(w, errBadRequest("ERR_BAD_REQUEST", "duplicate physical link"))
			return
		}
		selectedSet[selected[i]] = struct{}{}
	}
	undirected, err := domain.BuildUndirectedEdgesFromLinks(memberSet, links, selected)
	if err != nil {
		writeAPIError(w, errBadRequest(apperror.LinkNotReady, err.Error()))
		return
	}
	tree := domain.ValidateTreeSelection(domain.TreeSelectionInput{MemberNodeIDs: memberIDs, Edges: undirected})
	if !tree.OK {
		writeAPIError(w, apiError{
			Code: tree.ErrorCode, Message: tree.Message, HTTPStatus: http.StatusBadRequest,
			Details: map[string]any{"cycle": tree.Cycle},
		})
		return
	}
	used, err := s.cfg.Store.UsedOverlayHosts(ctx, req.CIDR)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	now := time.Now().UTC()
	netID := domain.LogicalNetworkID("net-" + uuid.NewString())
	net := domain.LogicalNetwork{
		ID: netID, Name: req.Name, CIDR: req.CIDR, DisplayColor: req.DisplayColor,
		Description: req.Description, State: domain.NetworkDraft, CreatedAt: now,
	}
	if err := s.cfg.Store.WithTx(ctx, func(tx *sql.Tx) error {
		if err := s.cfg.Store.InsertLogicalNetwork(ctx, tx, net); err != nil {
			return err
		}
		for _, nodeID := range memberIDs {
			ip, err := compiler.ParseCIDRHost(req.CIDR, used)
			if err != nil {
				return err
			}
			used[compilerStripHost(ip)] = struct{}{}
			if err := s.cfg.Store.InsertMember(ctx, tx, domain.Member{
				NetworkID: netID, NodeID: nodeID, OverlayIP: ip, JoinedAt: now,
			}); err != nil {
				return err
			}
		}
		for _, linkID := range selected {
			if err := s.cfg.Store.InsertEdge(ctx, tx, domain.Edge{
				NetworkID: netID, PhysicalLinkID: linkID, AddedAt: now,
			}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		if contains(err.Error(), "UNIQUE") {
			writeAPIError(w, errConflict(apperror.NetworkCIDROverlap, "name or cidr conflict"))
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, net)
}

func validHexColor(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for _, c := range s[1:] {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func compilerStripHost(ip string) string {
	for i := 0; i < len(ip); i++ {
		if ip[i] == '/' {
			return ip[:i]
		}
	}
	return ip
}

func (s *Server) handleActivateLogicalNetwork(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id := domain.LogicalNetworkID(r.PathValue("id"))
	ctx := r.Context()
	net, err := s.cfg.Store.GetLogicalNetwork(ctx, id)
	if err != nil {
		writeAPIError(w, errNotFound("network not found"))
		return
	}
	if net.State != domain.NetworkDraft {
		writeAPIError(w, errBadRequest(apperror.ConfigConflict, "network not activatable"))
		return
	}
	now := time.Now().UTC()
	reqJSON, _ := json.Marshal(map[string]string{
		"logical_network_id": string(id), "previous_network_state": string(net.State),
	})
	if err := s.cfg.Store.UpdateLogicalNetworkState(ctx, nil, id, domain.NetworkActivating); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	orch, err := s.orchestrator()
	if err != nil {
		_ = s.cfg.Store.UpdateLogicalNetworkState(ctx, nil, id, net.State)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	opID, err := PublishAndStart(ctx, s.cfg.Store, orch, domain.OpTypeActivateLogicalNet, string(reqJSON))
	if err != nil {
		_ = s.cfg.Store.UpdateLogicalNetworkState(ctx, nil, id, net.State)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_ = s.cfg.Store.InsertAudit(ctx, nil, uuid.NewString(), "admin", "activate_network", "logical_network", string(id), "{}", now)
	writeJSON(w, http.StatusOK, map[string]any{
		"operation_id": opID, "state": domain.NetworkActivating,
	})
}

func (s *Server) handleSimulateLogicalNetwork(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id := domain.LogicalNetworkID(r.PathValue("id"))
	ctx := r.Context()
	net, err := s.cfg.Store.GetLogicalNetwork(ctx, id)
	if err != nil {
		writeAPIError(w, errNotFound("network not found"))
		return
	}
	members, err := s.cfg.Store.ListLiveMembers(ctx, id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	edges, err := s.cfg.Store.ListLiveEdges(ctx, id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var edgeIDs []domain.PhysicalLinkID
	for _, e := range edges {
		edgeIDs = append(edgeIDs, e.PhysicalLinkID)
	}
	nodeMap, linkMap, _, refs, err := s.cfg.Store.LoadCompileInput(ctx, 0)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	spec := compiler.NetworkSpec{Network: *net, Members: members, EdgeIDs: edgeIDs}
	res, err := compiler.Compile(compiler.Input{
		Nodes: nodeMap, Links: linkMap, Networks: []compiler.NetworkSpec{spec},
		ControllerEndpoints: refs, ConfigVersion: 1,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"traces": res.Traces, "delivered": traceOK(res.Traces)})
}

func traceOK(traces []domain.FlowTrace) bool {
	for _, t := range traces {
		if !t.Delivered {
			return false
		}
	}
	return true
}

func (s *Server) handleDeleteLogicalNetwork(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id := domain.LogicalNetworkID(r.PathValue("id"))
	ctx := r.Context()
	net, err := s.cfg.Store.GetLogicalNetwork(ctx, id)
	if err != nil {
		writeAPIError(w, errNotFound("network not found"))
		return
	}
	if net.DeletedAt != nil || net.State == domain.NetworkDeleted {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err := s.cfg.Store.UpdateLogicalNetworkState(ctx, nil, id, domain.NetworkDeleting); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	orch, err := s.orchestrator()
	if err != nil {
		_ = s.cfg.Store.UpdateLogicalNetworkState(ctx, nil, id, net.State)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	reqJSON, _ := json.Marshal(map[string]string{
		"logical_network_id": string(id), "previous_network_state": string(net.State),
	})
	if _, err := PublishAndStart(ctx, s.cfg.Store, orch, domain.OpTypeDeleteLogicalNet, string(reqJSON)); err != nil {
		_ = s.cfg.Store.UpdateLogicalNetworkState(ctx, nil, id, net.State)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAddLeafLogicalNetwork(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id := domain.LogicalNetworkID(r.PathValue("id"))
	var req struct {
		NodeID         string `json:"node_id"`
		ParentNodeID   string `json:"parent_node_id"`
		PhysicalLinkID string `json:"physical_link_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeAPIError(w, errBadRequest("ERR_BAD_REQUEST", "bad json"))
		return
	}
	ctx := r.Context()
	net, err := s.cfg.Store.GetLogicalNetwork(ctx, id)
	if err != nil || net.State != domain.NetworkActive {
		writeAPIError(w, errBadRequest(apperror.AddLeafOnly, "network must be active"))
		return
	}
	members, err := s.cfg.Store.ListLiveMembers(ctx, id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	parent := domain.NodeID(req.ParentNodeID)
	leaf := domain.NodeID(req.NodeID)
	linkID := domain.PhysicalLinkID(req.PhysicalLinkID)
	parentOK, leafFree := false, true
	for _, m := range members {
		if m.NodeID == parent {
			parentOK = true
		}
		if m.NodeID == leaf {
			leafFree = false
		}
	}
	if !parentOK || !leafFree {
		writeAPIError(w, errBadRequest(apperror.NodeAlreadyMember, "invalid leaf join"))
		return
	}
	link, err := s.cfg.Store.GetPhysicalLink(ctx, linkID)
	if err != nil {
		writeAPIError(w, errNotFound("physical link not found"))
		return
	}
	if !link.State.IsUsableForLogicalNetwork() {
		writeAPIError(w, errBadRequest(apperror.LinkNotReady, "physical link not ready"))
		return
	}
	connects := (link.InitiatorNodeID == parent && link.ListenerNodeID == leaf) ||
		(link.InitiatorNodeID == leaf && link.ListenerNodeID == parent)
	if !connects {
		writeAPIError(w, errBadRequest(apperror.LinkNotReady, "physical link must connect parent and leaf"))
		return
	}
	used, err := s.cfg.Store.UsedOverlayHosts(ctx, net.CIDR)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	ip, err := compiler.ParseCIDRHost(net.CIDR, used)
	if err != nil {
		writeAPIError(w, errBadRequest(apperror.AddressPoolExhausted, err.Error()))
		return
	}
	now := time.Now().UTC()
	if err := s.cfg.Store.WithTx(ctx, func(tx *sql.Tx) error {
		if err := s.cfg.Store.UpsertMember(ctx, tx, domain.Member{
			NetworkID: id, NodeID: leaf, OverlayIP: ip, JoinedAt: now,
		}); err != nil {
			return err
		}
		return s.cfg.Store.UpsertEdge(ctx, tx, domain.Edge{
			NetworkID: id, PhysicalLinkID: linkID, AddedAt: now,
		})
	}); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	orch, err := s.orchestrator()
	if err != nil {
		_ = s.cfg.Store.RemoveNetworkMember(ctx, id, leaf, time.Now().UTC())
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	reqJSON, _ := json.Marshal(map[string]string{
		"logical_network_id": string(id), "node_id": req.NodeID, "parent_node_id": req.ParentNodeID,
		"physical_link_id": req.PhysicalLinkID,
	})
	if _, err := PublishAndStart(ctx, s.cfg.Store, orch, domain.OpTypeAddLeaf, string(reqJSON)); err != nil {
		_ = s.cfg.Store.RemoveNetworkMember(ctx, id, leaf, time.Now().UTC())
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"overlay_ip": ip})
}

func (s *Server) handleRemoveLeafLogicalNetwork(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id := domain.LogicalNetworkID(r.PathValue("id"))
	var req struct {
		NodeID string `json:"node_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeAPIError(w, errBadRequest("ERR_BAD_REQUEST", "bad json"))
		return
	}
	ctx := r.Context()
	leaf := domain.NodeID(req.NodeID)
	net, err := s.cfg.Store.GetLogicalNetwork(ctx, id)
	if err != nil || net.State != domain.NetworkActive {
		writeAPIError(w, errBadRequest(apperror.RemoveLeafOnly, "network must be active"))
		return
	}
	members, err := s.cfg.Store.ListLiveMembers(ctx, id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	edges, err := s.cfg.Store.ListLiveEdges(ctx, id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	links, err := s.cfg.Store.ListLivePhysicalLinks(ctx)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	memberSet := map[domain.NodeID]struct{}{}
	for _, m := range members {
		memberSet[m.NodeID] = struct{}{}
	}
	var selected []domain.PhysicalLinkID
	for _, e := range edges {
		selected = append(selected, e.PhysicalLinkID)
	}
	undirected, err := domain.BuildUndirectedEdgesFromLinks(memberSet, links, selected)
	if err != nil {
		writeAPIError(w, errBadRequest(apperror.RemoveLeafOnly, err.Error()))
		return
	}
	degree := 0
	for _, e := range undirected {
		if e.A == leaf || e.B == leaf {
			degree++
		}
	}
	if degree != 1 {
		writeAPIError(w, errBadRequest(apperror.NodeIsTransit, "only leaf nodes may be removed"))
		return
	}
	selectedSet := make(map[domain.PhysicalLinkID]struct{}, len(selected))
	for _, edgeID := range selected {
		selectedSet[edgeID] = struct{}{}
	}
	var leafLinkID domain.PhysicalLinkID
	for _, link := range links {
		if _, ok := selectedSet[link.ID]; ok && (link.InitiatorNodeID == leaf || link.ListenerNodeID == leaf) {
			leafLinkID = link.ID
			break
		}
	}
	if leafLinkID == "" {
		writeAPIError(w, errBadRequest(apperror.RemoveLeafOnly, "leaf edge not found"))
		return
	}
	now := time.Now().UTC()
	if err := s.cfg.Store.RemoveNetworkMember(ctx, id, leaf, now); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	orch, err := s.orchestrator()
	if err != nil {
		_ = s.cfg.Store.RestoreNetworkMember(ctx, id, leaf, leafLinkID)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	reqJSON, _ := json.Marshal(map[string]string{
		"logical_network_id": string(id), "node_id": req.NodeID, "physical_link_id": string(leafLinkID),
	})
	if _, err := PublishAndStart(ctx, s.cfg.Store, orch, domain.OpTypeRemoveLeaf, string(reqJSON)); err != nil {
		_ = s.cfg.Store.RestoreNetworkMember(ctx, id, leaf, leafLinkID)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
