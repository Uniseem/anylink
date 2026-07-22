package controlserver

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/FengYuchen1314/anylink/internal/apperror"
	"github.com/FengYuchen1314/anylink/internal/domain"
)

func (s *Server) handleValidateTree(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req struct {
		MemberNodeIDs   []string `json:"member_node_ids"`
		PhysicalLinkIDs []string `json:"physical_link_ids"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeAPIError(w, errBadRequest("ERR_BAD_REQUEST", "bad json"))
		return
	}
	ctx := r.Context()
	memberIDs := make([]domain.NodeID, 0, len(req.MemberNodeIDs))
	memberSet := map[domain.NodeID]struct{}{}
	for _, raw := range req.MemberNodeIDs {
		id := domain.NodeID(raw)
		memberIDs = append(memberIDs, id)
		memberSet[id] = struct{}{}
	}
	links, err := s.cfg.Store.ListLivePhysicalLinks(ctx)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	selected := make([]domain.PhysicalLinkID, len(req.PhysicalLinkIDs))
	for i, raw := range req.PhysicalLinkIDs {
		selected[i] = domain.PhysicalLinkID(raw)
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
	preview := map[string]string{}
	for _, id := range memberIDs {
		preview[string(id)] = "auto"
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "address_preview": preview})
}
