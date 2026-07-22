package controlserver

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/FengYuchen1314/anylink/internal/apperror"
	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/operation"
)

func (s *Server) handleGetOperationDetail(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id := domain.OperationID(r.PathValue("id"))
	ctx := r.Context()
	op, err := s.cfg.Store.GetOperation(ctx, id)
	if err != nil {
		writeAPIError(w, errNotFound("operation not found"))
		return
	}
	parts, err := s.cfg.Store.ListOperationParticipants(ctx, id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	meta := operation.ParseRequestMeta(op.RequestJSON)
	writeJSON(w, http.StatusOK, map[string]any{
		"operation":        op,
		"participants":     parts,
		"activation_order": meta.ActivationOrder,
	})
}

func (s *Server) handleRollbackOperation(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id := domain.OperationID(r.PathValue("id"))
	var req struct {
		Reason string `json:"reason"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req)
	op, err := s.cfg.Store.GetOperation(r.Context(), id)
	if err != nil {
		writeAPIError(w, errNotFound("operation not found"))
		return
	}
	if op.State == domain.OpCommitDecided || op.State == domain.OpSucceeded {
		writeAPIError(w, errBadRequest(apperror.ConfigConflict, "operation already committed"))
		return
	}
	orch, err := s.orchestrator()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	reason := req.Reason
	if reason == "" {
		reason = "admin rollback"
	}
	if err := orch.RollbackOperation(r.Context(), id, reason); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"operation_id": id, "state": domain.OpRollingBack})
}
