package controlserver

import (
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/FengYuchen1314/anylink/internal/domain"
)

func (s *Server) handleAlerts(w http.ResponseWriter, r *http.Request) {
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
	ops, err := s.cfg.Store.ListOperations(ctx, 20)
	if err != nil {
		fmt.Fprintln(os.Stderr, "controlserver: ListOperations:", err)
	}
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
