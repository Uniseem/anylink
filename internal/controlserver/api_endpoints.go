package controlserver

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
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
	req.Scheme = strings.ToLower(strings.TrimSpace(req.Scheme))
	if req.Scheme == "" {
		req.Scheme = "https"
	}
	req.Host = strings.TrimSpace(strings.Trim(req.Host, "[]"))
	ip := net.ParseIP(req.Host)
	invalidHost := strings.ContainsAny(req.Host, " /\\\t\r\n?#@")
	if req.Host == "" || req.Port <= 0 || req.Port > 65535 || req.Scheme != "https" || invalidHost || (ip != nil && ip.IsUnspecified()) {
		writeAPIError(w, errBadRequest(apperror.InvalidEndpoint, "invalid endpoint"))
		return
	}
	if err := domain.ValidateEndpoint(domain.Endpoint{Host: req.Host, Port: uint16(req.Port)}); err != nil {
		writeAPIError(w, errBadRequest(apperror.InvalidEndpoint, err.Error()))
		return
	}
	s.endpointMu.Lock()
	defer s.endpointMu.Unlock()
	existing, err := s.cfg.Store.ListControllerEndpoints(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	hosts := make([]string, 0, len(existing)+1)
	for _, item := range existing {
		if strings.EqualFold(item.Scheme, req.Scheme) && strings.EqualFold(item.Host, req.Host) && int(item.Port) == req.Port && item.State != domain.EndpointRetired {
			writeAPIError(w, errConflict(apperror.InvalidEndpoint, "controller endpoint already exists"))
			return
		}
		hosts = append(hosts, item.Host)
	}
	hosts = append(hosts, req.Host)
	if err := s.reissueControllerCertificate(hosts); err != nil {
		http.Error(w, "could not prepare TLS certificate for endpoint: "+err.Error(), http.StatusInternalServerError)
		return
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
	if err := ProbeControllerEndpoint(ctx, ep.BaseURL(), s.cfg.CACertPEM, s.cfg.Identity.NetworkID); err != nil {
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
	s.endpointMu.Lock()
	defer s.endpointMu.Unlock()
	ep, err := s.cfg.Store.GetControllerEndpoint(ctx, id)
	if err != nil {
		writeAPIError(w, errNotFound("endpoint not found"))
		return
	}
	if ep.State == domain.EndpointActivePrimary {
		writeJSON(w, http.StatusOK, map[string]any{"state": domain.EndpointActivePrimary})
		return
	}
	if ep.ValidatedAt == nil {
		writeAPIError(w, errBadRequest(apperror.ControllerNotAcked, "endpoint not validated"))
		return
	}
	existing, err := s.cfg.Store.ListControllerEndpoints(ctx)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	previousStates := make(map[domain.ControllerEndpointID]domain.ControllerEndpointState, len(existing))
	for _, item := range existing {
		previousStates[item.ID] = item.State
	}
	if err := s.cfg.Store.PromoteControllerEndpoint(ctx, id); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	oldIdentity, err := s.persistPrimaryEndpoint(ep)
	if err != nil {
		_ = s.cfg.Store.RestoreControllerEndpointStates(ctx, previousStates)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	rollback := func() {
		_ = s.cfg.Store.RestoreControllerEndpointStates(ctx, previousStates)
		_ = writeServerFileAtomic(filepath.Join(s.cfg.DataDir, "identity", "identity.json"), oldIdentity, 0o600)
	}
	orch, err := s.orchestrator()
	if err != nil {
		rollback()
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	previousStateStrings := make(map[string]string, len(previousStates))
	for endpointID, state := range previousStates {
		previousStateStrings[string(endpointID)] = string(state)
	}
	reqJSON, _ := json.Marshal(map[string]any{
		"controller_endpoint_id": string(id), "previous_controller_endpoint_states": previousStateStrings,
	})
	if _, err := PublishAndStart(ctx, s.cfg.Store, orch, domain.OpTypePromoteControllerEP, string(reqJSON)); err != nil {
		rollback()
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
	s.endpointMu.Lock()
	defer s.endpointMu.Unlock()
	ep, err := s.cfg.Store.GetControllerEndpoint(ctx, id)
	if err != nil {
		writeAPIError(w, errNotFound("endpoint not found"))
		return
	}
	if ep.State == domain.EndpointActivePrimary {
		writeAPIError(w, errBadRequest(apperror.ControllerNotAcked, "promote another validated endpoint before retiring the primary"))
		return
	}
	if ep.State == domain.EndpointRetired || ep.State == domain.EndpointRetiring {
		writeJSON(w, http.StatusOK, map[string]any{"state": ep.State})
		return
	}
	previousStates := map[string]string{string(id): string(ep.State)}
	if err := s.cfg.Store.SetControllerEndpointState(ctx, id, domain.EndpointRetiring); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	orch, err := s.orchestrator()
	if err != nil {
		_ = s.cfg.Store.SetControllerEndpointState(ctx, id, ep.State)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	reqJSON, _ := json.Marshal(map[string]any{
		"controller_endpoint_id": string(id), "previous_controller_endpoint_states": previousStates,
	})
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

func (s *Server) persistPrimaryEndpoint(ep *domain.ControllerEndpoint) ([]byte, error) {
	path := filepath.Join(s.cfg.DataDir, "identity", "identity.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	updated, err := identityWithPrimaryEndpoint(raw, ep)
	if err != nil {
		return nil, err
	}
	if err := writeServerFileAtomic(path, updated, 0o600); err != nil {
		return nil, err
	}
	return raw, nil
}

func identityWithPrimaryEndpoint(raw []byte, ep *domain.ControllerEndpoint) ([]byte, error) {
	if ep == nil {
		return nil, fmt.Errorf("controlserver: missing primary endpoint")
	}
	var identity map[string]any
	if err := json.Unmarshal(raw, &identity); err != nil {
		return nil, err
	}
	// listen_host is the local socket bind address and must not follow a public
	// DNS name or reverse-proxy endpoint. Promotion changes only public identity.
	identity["public_url"] = ep.BaseURL()
	return json.MarshalIndent(identity, "", "  ")
}
