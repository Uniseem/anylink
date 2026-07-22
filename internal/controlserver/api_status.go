package controlserver

import (
	"net/http"
	"strconv"

	"github.com/FengYuchen1314/anylink/internal/domain"
)

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ctx := r.Context()
	nodes, _ := s.cfg.Store.ListLiveNodes(ctx)
	links, _ := s.cfg.Store.ListLivePhysicalLinks(ctx)
	nets, _ := s.cfg.Store.ListLogicalNetworks(ctx)
	ops, _ := s.cfg.Store.ListOperations(ctx, 10)
	writeJSON(w, http.StatusOK, map[string]any{
		"network_id":        s.cfg.Identity.NetworkID,
		"nodes":             len(nodes),
		"physical_links":    len(links),
		"logical_networks":  len(nets),
		"recent_operations": ops,
	})
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ctx := r.Context()
	nodes, _ := s.cfg.Store.ListLiveNodes(ctx)
	var online, linked int
	for _, n := range nodes {
		if n.State == domain.NodeOnlineLinked || n.State == domain.NodeOnlineUnlinked {
			online++
		}
		if n.State == domain.NodeOnlineLinked {
			linked++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"nodes_online": online, "nodes_linked": linked,
	})
}

func (s *Server) handleListAudit(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	limit := 100
	if q := r.URL.Query().Get("limit"); q != "" {
		if n, err := strconv.Atoi(q); err == nil {
			limit = n
		}
	}
	events, err := s.cfg.Store.ListAuditEvents(r.Context(), limit)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"audit_events": events})
}

func (s *Server) handleListOperations(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ops, err := s.cfg.Store.ListOperations(r.Context(), 50)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"operations": ops})
}

func (s *Server) handleGetOperation(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	op, err := s.cfg.Store.GetOperation(r.Context(), domain.OperationID(r.PathValue("id")))
	if err != nil {
		writeAPIError(w, errNotFound("operation not found"))
		return
	}
	writeJSON(w, http.StatusOK, op)
}
