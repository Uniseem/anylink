package controlserver

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"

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
	if req.Name == "" {
		writeAPIError(w, errBadRequest("ERR_BAD_REQUEST", "name required"))
		return
	}
	if err := s.cfg.Store.UpdateNodeName(r.Context(), id, req.Name); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	node, _ := s.cfg.Store.GetNode(r.Context(), id)
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) handleDeleteNode(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id := domain.NodeID(r.PathValue("id"))
	now := time.Now().UTC()
	if err := s.cfg.Store.SoftDeleteNode(r.Context(), id, now); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_ = s.cfg.Store.InsertAudit(r.Context(), nil, uuid.NewString(), "admin", "delete_node", "node", string(id), "{}", now)
	w.WriteHeader(http.StatusNoContent)
}
