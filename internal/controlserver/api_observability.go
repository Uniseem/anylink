package controlserver

import (
	"net/http"
	"time"

	"github.com/FengYuchen1314/anylink/internal/domain"
)

func (s *Server) handleAlerts(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ctx := r.Context()
	nodes, _ := s.cfg.Store.ListLiveNodes(ctx)
	links, _ := s.cfg.Store.ListLivePhysicalLinks(ctx)
	ops, _ := s.cfg.Store.ListOperations(ctx, 20)
	var alerts []map[string]any
	for _, n := range nodes {
		if n.State == domain.NodeOffline {
			alerts = append(alerts, map[string]any{
				"level": "warning", "code": "NODE_OFFLINE", "node_id": n.ID,
			})
		}
		if n.DesiredConfigVersion > n.AppliedConfigVersion {
			alerts = append(alerts, map[string]any{
				"level": "info", "code": "CONFIG_DRIFT", "node_id": n.ID,
				"desired": n.DesiredConfigVersion, "applied": n.AppliedConfigVersion,
			})
		}
	}
	now := time.Now().UTC()
	for _, l := range links {
		switch l.State {
		case domain.LinkFailed, domain.LinkDown:
			alerts = append(alerts, map[string]any{
				"level": "error", "code": "LINK_UNHEALTHY", "physical_link_id": l.ID, "state": l.State,
			})
		case domain.LinkHandshaking:
			if l.CreatedAt.Before(now.Add(-10 * time.Minute)) {
				alerts = append(alerts, map[string]any{
					"level": "warning", "code": "LINK_HANDSHAKE_STALE", "physical_link_id": l.ID,
				})
			}
		}
	}
	for _, op := range ops {
		if op.State == domain.OpFailed || op.State == domain.OpRollingBack {
			alerts = append(alerts, map[string]any{
				"level": "error", "code": "OPERATION_FAILED", "operation_id": op.ID, "state": op.State,
			})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"alerts": alerts})
}
