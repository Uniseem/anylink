package controlserver

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"strings"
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
	if req.EndpointPort < 1 || req.EndpointPort > 65535 || req.PersistentKeepalive < 0 || req.PersistentKeepalive > 65535 ||
		(req.MTU != nil && (*req.MTU < 576 || *req.MTU > 9000)) {
		writeAPIError(w, errBadRequest(apperror.InvalidEndpoint, "port, keepalive, or MTU out of range"))
		return
	}
	req.EndpointHost = strings.TrimSpace(strings.Trim(req.EndpointHost, "[]"))
	ctx := r.Context()
	initiator := domain.NodeID(req.InitiatorNodeID)
	listener := domain.NodeID(req.ListenerNodeID)
	in, err := s.cfg.Store.GetNode(ctx, initiator)
	if err != nil {
		writeAPIError(w, errNotFound("initiator not found"))
		return
	}
	ln, err := s.cfg.Store.GetNode(ctx, listener)
	if err != nil {
		writeAPIError(w, errNotFound("listener not found"))
		return
	}
	keep := domain.DefaultInitiatorKeepalive
	if req.PersistentKeepalive > 0 {
		keep = uint16(req.PersistentKeepalive)
	}
	ep := domain.Endpoint{Host: req.EndpointHost, Port: uint16(req.EndpointPort)}
	var mtu *uint16
	if req.MTU != nil {
		v := uint16(*req.MTU)
		mtu = &v
	}
	liveLinks, err := s.cfg.Store.ListLivePhysicalLinks(ctx)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := domain.ValidateCreatePhysicalLink(domain.CreatePhysicalLinkInput{
		Name: req.Name, InitiatorNodeID: initiator, ListenerNodeID: listener,
		Endpoint: ep, PersistentKeepalive: &keep, MTU: mtu,
	}, in, ln, liveLinks); err != nil {
		writeAPIError(w, errBadRequest(domain.ErrCode(err), err.Error()))
		return
	}
	now := time.Now().UTC()
	link := domain.PhysicalLink{
		ID: domain.PhysicalLinkID(uuid.NewString()), Name: req.Name,
		InitiatorNodeID: initiator, ListenerNodeID: listener,
		Endpoint:            ep,
		PersistentKeepalive: keep, State: domain.LinkDraft, CreatedAt: now,
	}
	link.MTU = mtu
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
	if req.EndpointHost == "" || req.EndpointPort <= 0 || req.EndpointPort > 65535 {
		writeAPIError(w, errBadRequest(apperror.InvalidEndpoint, "invalid endpoint"))
		return
	}
	req.EndpointHost = strings.TrimSpace(strings.Trim(req.EndpointHost, "[]"))
	link, err := s.cfg.Store.GetPhysicalLink(r.Context(), id)
	if err != nil {
		writeAPIError(w, errNotFound("link not found"))
		return
	}
	ep := domain.Endpoint{Host: req.EndpointHost, Port: uint16(req.EndpointPort)}
	if link.State != domain.LinkDraft {
		if err := domain.ValidateEndpointUpdate(*link, ep); err != nil {
			writeAPIError(w, errBadRequest(domain.ErrCode(err), err.Error()))
			return
		}
	} else if err := domain.ValidateEndpoint(ep); err != nil {
		writeAPIError(w, errBadRequest(domain.ErrCode(err), err.Error()))
		return
	}
	ctx := r.Context()
	if link.State == domain.LinkReadyUnused || link.State == domain.LinkInUse {
		prev := string(link.State)
		reqJSON, _ := json.Marshal(map[string]any{
			"physical_link_id":       string(id),
			"initiator_node_id":      string(link.InitiatorNodeID),
			"listener_node_id":       string(link.ListenerNodeID),
			"previous_link_state":    prev,
			"previous_endpoint_host": link.Endpoint.Host,
			"previous_endpoint_port": link.Endpoint.Port,
		})
		if err := s.cfg.Store.UpdatePhysicalLinkEndpoint(ctx, nil, id, ep); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if err := s.cfg.Store.UpdatePhysicalLinkState(ctx, nil, id, domain.LinkUpdating); err != nil {
			_ = s.cfg.Store.UpdatePhysicalLinkEndpoint(ctx, nil, id, link.Endpoint)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		orch, err := s.orchestrator()
		if err != nil {
			_ = s.cfg.Store.UpdatePhysicalLinkEndpoint(ctx, nil, id, link.Endpoint)
			_ = s.cfg.Store.UpdatePhysicalLinkState(ctx, nil, id, domain.PhysicalLinkState(prev))
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		opID, err := PublishAndStart(ctx, s.cfg.Store, orch, domain.OpTypeUpdateLinkEndpoint, string(reqJSON))
		if err != nil {
			_ = s.cfg.Store.UpdatePhysicalLinkEndpoint(ctx, nil, id, link.Endpoint)
			_ = s.cfg.Store.UpdatePhysicalLinkState(ctx, nil, id, domain.PhysicalLinkState(prev))
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		link.Endpoint = ep
		link.State = domain.LinkUpdating
		writeJSON(w, http.StatusOK, map[string]any{"link": link, "operation_id": opID})
		return
	}
	if err := s.cfg.Store.UpdatePhysicalLinkEndpoint(ctx, nil, id, ep); err != nil {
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
	ctx := r.Context()
	link, err := s.cfg.Store.GetPhysicalLink(ctx, id)
	if err != nil {
		writeAPIError(w, errNotFound("link not found"))
		return
	}
	if link.State == domain.LinkInUse {
		writeAPIError(w, errConflict(apperror.LinkInUse, "link in use by network"))
		return
	}
	inUse, err := s.cfg.Store.LinkReferencedByNetwork(ctx, id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if inUse {
		writeAPIError(w, errConflict(apperror.LinkInUse, "link referenced by network"))
		return
	}
	if err := s.cfg.Store.UpdatePhysicalLinkState(ctx, nil, id, domain.LinkDeleting); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	orch, err := s.orchestrator()
	if err != nil {
		_ = s.cfg.Store.UpdatePhysicalLinkState(ctx, nil, id, link.State)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	reqJSON, _ := json.Marshal(map[string]string{
		"physical_link_id":    string(id),
		"initiator_node_id":   string(link.InitiatorNodeID),
		"listener_node_id":    string(link.ListenerNodeID),
		"previous_link_state": string(link.State),
	})
	opID, err := PublishAndStart(ctx, s.cfg.Store, orch, domain.OpTypeDeletePhysicalLink, string(reqJSON))
	if err != nil {
		_ = s.cfg.Store.UpdatePhysicalLinkState(ctx, nil, id, link.State)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"operation_id": opID, "state": domain.LinkDeleting,
	})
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
	reqJSON, _ := json.Marshal(map[string]string{
		"physical_link_id":  string(id),
		"initiator_node_id": string(link.InitiatorNodeID),
		"listener_node_id":  string(link.ListenerNodeID),
	})
	if err := s.cfg.Store.UpdatePhysicalLinkState(ctx, nil, id, domain.LinkPreparingListener); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	orch, err := s.orchestrator()
	if err != nil {
		_ = s.cfg.Store.UpdatePhysicalLinkState(ctx, nil, id, domain.LinkDraft)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	opID, err := PublishAndStart(ctx, s.cfg.Store, orch, domain.OpTypeCreatePhysicalLink, string(reqJSON))
	if err != nil {
		_ = s.cfg.Store.UpdatePhysicalLinkState(ctx, nil, id, domain.LinkDraft)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"operation_id": opID, "state": domain.LinkPreparingListener})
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
