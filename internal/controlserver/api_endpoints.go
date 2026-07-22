package controlserver

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/FengYuchen1314/anylink/internal/apperror"
	"github.com/FengYuchen1314/anylink/internal/domain"
)

func (s *Server) handleListControllerEndpoints(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	eps, err := s.cfg.Store.ListControllerEndpoints(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"controller_endpoints": eps})
}

func (s *Server) handleCreateControllerEndpoint(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req struct {
		Scheme   string `json:"scheme"`
		Host     string `json:"host"`
		Port     int    `json:"port"`
		Priority int    `json:"priority"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeAPIError(w, errBadRequest("ERR_BAD_REQUEST", "bad json"))
		return
	}
	if req.Host == "" || req.Port <= 0 {
		writeAPIError(w, errBadRequest(apperror.InvalidEndpoint, "invalid endpoint"))
		return
	}
	if req.Scheme == "" {
		req.Scheme = "https"
	}
	now := time.Now().UTC()
	ep := domain.ControllerEndpoint{
		ID:     domain.ControllerEndpointID("cep-" + uuid.NewString()),
		Scheme: req.Scheme, Host: req.Host, Port: uint16(req.Port),
		Priority: req.Priority, State: domain.EndpointCandidate, CreatedAt: now,
	}
	if err := s.cfg.Store.InsertControllerEndpoint(r.Context(), nil, ep); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, ep)
}

func (s *Server) handleValidateControllerEndpoint(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id := domain.ControllerEndpointID(r.PathValue("id"))
	ctx := r.Context()
	ep, err := s.cfg.Store.GetControllerEndpoint(ctx, id)
	if err != nil {
		writeAPIError(w, errNotFound("endpoint not found"))
		return
	}
	if err := ProbeControllerEndpoint(ctx, ep.BaseURL(), s.cfg.CACertPEM); err != nil {
		writeAPIError(w, errBadRequest(apperror.ControllerUnreachable, err.Error()))
		return
	}
	now := time.Now().UTC()
	if err := s.cfg.Store.ValidateControllerEndpoint(ctx, id, now); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"validated_at": now.Format(time.RFC3339)})
}

func (s *Server) handlePromoteControllerEndpoint(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id := domain.ControllerEndpointID(r.PathValue("id"))
	ctx := r.Context()
	ep, err := s.cfg.Store.GetControllerEndpoint(ctx, id)
	if err != nil {
		writeAPIError(w, errNotFound("endpoint not found"))
		return
	}
	if ep.ValidatedAt == nil {
		writeAPIError(w, errBadRequest(apperror.ControllerNotAcked, "endpoint not validated"))
		return
	}
	if err := s.cfg.Store.PromoteControllerEndpoint(ctx, id); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	orch, err := s.orchestrator()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	reqJSON, _ := json.Marshal(map[string]string{"controller_endpoint_id": string(id)})
	if _, err := PublishAndStart(ctx, s.cfg.Store, orch, domain.OpTypePromoteControllerEP, string(reqJSON)); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"state": domain.EndpointActivePrimary})
}

func (s *Server) handleRetireControllerEndpoint(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id := domain.ControllerEndpointID(r.PathValue("id"))
	ctx := r.Context()
	ep, err := s.cfg.Store.GetControllerEndpoint(ctx, id)
	if err != nil {
		writeAPIError(w, errNotFound("endpoint not found"))
		return
	}
	if ep.State == domain.EndpointRetired || ep.State == domain.EndpointRetiring {
		writeJSON(w, http.StatusOK, map[string]any{"state": ep.State})
		return
	}
	if err := s.cfg.Store.SetControllerEndpointState(ctx, id, domain.EndpointRetiring); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	orch, err := s.orchestrator()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	reqJSON, _ := json.Marshal(map[string]string{"controller_endpoint_id": string(id)})
	opID, err := PublishAndStart(ctx, s.cfg.Store, orch, domain.OpTypeRetireControllerEP, string(reqJSON))
	if err != nil {
		_ = s.cfg.Store.SetControllerEndpointState(ctx, id, ep.State)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"operation_id": opID, "state": domain.EndpointRetiring,
	})
}
