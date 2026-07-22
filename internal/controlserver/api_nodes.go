package controlserver

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/FengYuchen1314/anylink/internal/apperror"
	"github.com/FengYuchen1314/anylink/internal/domain"
)

func (s *Server) handleListNodes(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	nodes, err := s.cfg.Store.ListLiveNodes(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"nodes": nodes})
}

func (s *Server) handleGetNode(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id := domain.NodeID(r.PathValue("id"))
	node, err := s.cfg.Store.GetNode(r.Context(), id)
	if err != nil {
		writeAPIError(w, errNotFound("node not found"))
		return
	}
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) handlePatchNode(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id := domain.NodeID(r.PathValue("id"))
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeAPIError(w, errBadRequest("ERR_BAD_REQUEST", "bad json"))
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 128 || strings.IndexFunc(req.Name, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
		writeAPIError(w, errBadRequest("ERR_BAD_REQUEST", "valid name required"))
		return
	}
	if _, err := s.cfg.Store.GetNode(r.Context(), id); err != nil {
		writeAPIError(w, errNotFound("node not found"))
		return
	}
	if err := s.cfg.Store.UpdateNodeName(r.Context(), id, req.Name); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	node, _ := s.cfg.Store.GetNode(r.Context(), id)
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) handleListNodeConfigs(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id := domain.NodeID(r.PathValue("id"))
	rows, err := s.cfg.Store.ListNodeConfigs(r.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"configs": rows})
}

func (s *Server) handleDeleteNode(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id := domain.NodeID(r.PathValue("id"))
	ctx := r.Context()
	node, err := s.cfg.Store.GetNode(ctx, id)
	if err != nil {
		writeAPIError(w, errNotFound("node not found"))
		return
	}
	if node.DeletedAt != nil || node.State == domain.NodeDeleted {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	links, err := s.cfg.Store.ListLivePhysicalLinks(ctx)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	for _, link := range links {
		if link.InitiatorNodeID == id || link.ListenerNodeID == id {
			writeAPIError(w, errConflict(apperror.LinkInUse, "delete physical links for this node first"))
			return
		}
	}
	nets, membersByNet, edgesByNet, err := s.cfg.Store.LoadNetworkTopologyForValidation(ctx, id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := domain.ValidateNodeDeletion(id, nets, membersByNet, edgesByNet); err != nil {
		writeAPIError(w, errBadRequest(domain.ErrCode(err), err.Error()))
		return
	}
	now := time.Now().UTC()
	if err := s.cfg.Store.SoftDeleteNode(ctx, id, now); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_ = s.cfg.Store.InsertAudit(ctx, nil, uuid.NewString(), "admin", "delete_node", "node", string(id), "{}", now)
	w.WriteHeader(http.StatusNoContent)
}
