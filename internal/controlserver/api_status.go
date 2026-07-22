package controlserver

import (
	"fmt"
	"net/http"
	"os"
	"strconv"

	"github.com/FengYuchen1314/anylink/internal/domain"
)

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ctx := r.Context()
	nodes, err := s.cfg.Store.ListLiveNodes(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "controlserver: ListLiveNodes:", err)
	}
	links, err := s.cfg.Store.ListLivePhysicalLinks(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "controlserver: ListLivePhysicalLinks:", err)
	}
	nets, err := s.cfg.Store.ListLogicalNetworks(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "controlserver: ListLogicalNetworks:", err)
	}
	ops, err := s.cfg.Store.ListOperations(ctx, 10)
	if err != nil {
		fmt.Fprintln(os.Stderr, "controlserver: ListOperations:", err)
	}
	nodeSummaries := make([]map[string]any, 0, len(nodes))
	for _, n := range nodes {
		nodeSummaries = append(nodeSummaries, map[string]any{
			"id": n.ID, "name": n.Name, "state": n.State,
			"wg_listen_port": n.WGListenPort, "transport_ip": n.TransportIP,
			"desired_config_version": n.DesiredConfigVersion,
			"applied_config_version": n.AppliedConfigVersion,
		})
	}
	linkSummaries := make([]map[string]any, 0, len(links))
	for _, l := range links {
		linkSummaries = append(linkSummaries, map[string]any{
			"id": l.ID, "name": l.Name, "state": l.State,
			"initiator_node_id": l.InitiatorNodeID, "listener_node_id": l.ListenerNodeID,
			"endpoint": l.Endpoint, "last_handshake": l.LastHandshake,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"network_id":        s.cfg.Identity.NetworkID,
		"nodes":             len(nodes),
		"physical_links":    len(links),
		"logical_networks":  len(nets),
		"recent_operations": ops,
		"node_summaries":    nodeSummaries,
		"link_summaries":    linkSummaries,
	})
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ctx := r.Context()
	nodes, err := s.cfg.Store.ListLiveNodes(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "controlserver: ListLiveNodes:", err)
	}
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
		if n, err := strconv.Atoi(q); err == nil && n > 0 && n <= 1000 {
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
