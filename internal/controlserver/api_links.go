package controlserver

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/FengYuchen1314/anylink/internal/apperror"
	"github.com/FengYuchen1314/anylink/internal/domain"
)

func (s *Server) handleListPhysicalLinks(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	links, err := s.cfg.Store.ListLivePhysicalLinks(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"physical_links": links})
}

func (s *Server) handleGetPhysicalLink(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	link, err := s.cfg.Store.GetPhysicalLink(r.Context(), domain.PhysicalLinkID(r.PathValue("id")))
	if err != nil {
		if err == sql.ErrNoRows {
			writeAPIError(w, errNotFound("link not found"))
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, link)
}

func (s *Server) handleCreatePhysicalLink(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req struct {
		Name                string `json:"name"`
		InitiatorNodeID     string `json:"initiator_node_id"`
		ListenerNodeID      string `json:"listener_node_id"`
		EndpointHost        string `json:"endpoint_host"`
		EndpointPort        int    `json:"endpoint_port"`
		PersistentKeepalive int    `json:"persistent_keepalive"`
		MTU                 *int   `json:"mtu"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeAPIError(w, errBadRequest("ERR_BAD_REQUEST", "bad json"))
		return
	}
	ctx := r.Context()
	initiator := domain.NodeID(req.InitiatorNodeID)
	listener := domain.NodeID(req.ListenerNodeID)
	if initiator == listener || req.EndpointHost == "" || req.EndpointPort <= 0 {
		writeAPIError(w, errBadRequest(apperror.InvalidEndpoint, "invalid link parameters"))
		return
	}
	in, err := s.cfg.Store.GetNode(ctx, initiator)
	if err != nil || !in.CanCreatePhysicalLink() {
		writeAPIError(w, errBadRequest(apperror.NodeOffline, "initiator not ready"))
		return
	}
	ln, err := s.cfg.Store.GetNode(ctx, listener)
	if err != nil || !ln.CanCreatePhysicalLink() {
		writeAPIError(w, errBadRequest(apperror.NodeOffline, "listener not ready"))
		return
	}
	keep := domain.DefaultInitiatorKeepalive
	if req.PersistentKeepalive > 0 {
		keep = uint16(req.PersistentKeepalive)
	}
	now := time.Now().UTC()
	link := domain.PhysicalLink{
		ID: domain.PhysicalLinkID(uuid.NewString()), Name: req.Name,
		InitiatorNodeID: initiator, ListenerNodeID: listener,
		Endpoint:            domain.Endpoint{Host: req.EndpointHost, Port: uint16(req.EndpointPort)},
		PersistentKeepalive: keep, State: domain.LinkDraft, CreatedAt: now,
	}
	if req.MTU != nil {
		v := uint16(*req.MTU)
		link.MTU = &v
	}
	if err := s.cfg.Store.InsertPhysicalLink(ctx, nil, link); err != nil {
		if isUnique(err) {
			writeAPIError(w, errConflict(apperror.DuplicateLink, "duplicate link pair"))
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_ = s.cfg.Store.InsertAudit(ctx, nil, uuid.NewString(), "admin", "create_physical_link", "physical_link", string(link.ID), "{}", now)
	writeJSON(w, http.StatusCreated, link)
}

func (s *Server) handlePatchPhysicalLinkEndpoint(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id := domain.PhysicalLinkID(r.PathValue("id"))
	var req struct {
		EndpointHost string `json:"endpoint_host"`
		EndpointPort int    `json:"endpoint_port"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeAPIError(w, errBadRequest("ERR_BAD_REQUEST", "bad json"))
		return
	}
	if req.EndpointHost == "" || req.EndpointPort <= 0 {
		writeAPIError(w, errBadRequest(apperror.InvalidEndpoint, "invalid endpoint"))
		return
	}
	link, err := s.cfg.Store.GetPhysicalLink(r.Context(), id)
	if err != nil {
		writeAPIError(w, errNotFound("link not found"))
		return
	}
	if link.RolesFrozen() {
		// endpoint update allowed per §8 but not role swap
	}
	ep := domain.Endpoint{Host: req.EndpointHost, Port: uint16(req.EndpointPort)}
	if err := s.cfg.Store.UpdatePhysicalLinkEndpoint(r.Context(), nil, id, ep); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	link.Endpoint = ep
	writeJSON(w, http.StatusOK, link)
}

func (s *Server) handleDeletePhysicalLink(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id := domain.PhysicalLinkID(r.PathValue("id"))
	now := time.Now().UTC()
	if err := s.cfg.Store.SoftDeletePhysicalLink(r.Context(), nil, id, now); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePreparePhysicalLink(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id := domain.PhysicalLinkID(r.PathValue("id"))
	ctx := r.Context()
	link, err := s.cfg.Store.GetPhysicalLink(ctx, id)
	if err != nil {
		writeAPIError(w, errNotFound("link not found"))
		return
	}
	if link.State != domain.LinkDraft {
		writeAPIError(w, errBadRequest(apperror.LinkNotReady, "link must be draft"))
		return
	}
	now := time.Now().UTC()
	opID := domain.OperationID("op-" + uuid.NewString())
	reqJSON, _ := json.Marshal(map[string]string{"physical_link_id": string(id)})
	if err := s.cfg.Store.WithTx(ctx, func(tx *sql.Tx) error {
		if err := s.cfg.Store.UpdatePhysicalLinkState(ctx, tx, id, domain.LinkPreparingListener); err != nil {
			return err
		}
		return s.cfg.Store.InsertOperation(ctx, tx, domain.Operation{
			ID: opID, Type: domain.OpTypeCreatePhysicalLink, State: domain.OpPreparing,
			RequestJSON: string(reqJSON), CreatedAt: now, UpdatedAt: now,
		})
	}); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_ = s.cfg.Store.UpdatePhysicalLinkState(ctx, nil, id, domain.LinkReadyUnused)
	_ = s.cfg.Store.UpdateOperationState(ctx, nil, opID, domain.OpSucceeded, `{}`)
	if _, err := CompileAndPublish(ctx, s.cfg.Store); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"operation_id": opID, "state": domain.LinkReadyUnused})
}

func isUnique(err error) bool {
	return err != nil && (contains(err.Error(), "UNIQUE constraint failed"))
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
