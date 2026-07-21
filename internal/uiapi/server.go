// Package uiapi is the Control UI HTTP API adapter (§18 / T13).
// It enforces allowlist, session/CSRF, idempotency, and redaction;
// business mutations are delegated to controller services (no local FIB/compiler).
package uiapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"anylink/internal/controller/operations"
)

// Service is the controller-facing surface the UI adapter may call.
// Path preview and topology must not reimplement routing here.
type Service interface {
	Topology() map[string]any
	PathPreview(srcNode, dstNode uint64) map[string]any
	GetLink(id uint64) (*operations.Link, error)
}

// MemoryService is a test/dev stub that delegates link reads to operations.Store.
type MemoryService struct {
	Ops      *operations.Store
	topology map[string]any
}

func NewMemoryService(ops *operations.Store) *MemoryService {
	return &MemoryService{
		Ops: ops,
		topology: map[string]any{
			"nodes": []any{},
			"links": []any{},
		},
	}
}

// SetTopology replaces the topology payload returned by GET /ui/api/topology.
func (m *MemoryService) SetTopology(t map[string]any) {
	if t == nil {
		t = map[string]any{}
	}
	m.topology = t
}

func (m *MemoryService) Topology() map[string]any { return m.topology }

func (m *MemoryService) PathPreview(srcNode, dstNode uint64) map[string]any {
	// Adapter only: callers supply resolved preview from controller/resolver elsewhere.
	// Returning an explicit "delegated" payload avoids inventing FIB logic in UI.
	return map[string]any{
		"src_node_id": srcNode,
		"dst_node_id": dstNode,
		"engine":      "controller_resolver",
		"paths":       []any{},
	}
}

func (m *MemoryService) GetLink(id uint64) (*operations.Link, error) {
	return m.Ops.Get(id)
}

// TokenCreator issues Join Ticket/Bundle material once on create_token.
// Return value is merged into the 202 response; must not log Bundle contents.
type TokenCreator func(body []byte) (map[string]any, error)

// Server hosts /ui/api per OpenAPI.
type Server struct {
	Access          AccessConfig
	Sessions        *SessionStore
	Admin           PasswordHash
	Username        string
	Kernel          *MutationKernel
	Svc             Service
	CreateJoinToken TokenCreator
}

func NewServer(adminPassword string, svc Service, revision uint64) (*Server, error) {
	ph, err := HashPassword(adminPassword)
	if err != nil {
		return nil, err
	}
	return NewServerWithHash(ph, "admin", svc, revision), nil
}

// NewServerWithHash builds a Server from a persisted Argon2id hash (§18.3).
func NewServerWithHash(admin PasswordHash, username string, svc Service, revision uint64) *Server {
	if username == "" {
		username = "admin"
	}
	return &Server{
		Access:   DefaultAccessConfig(),
		Sessions: NewSessionStore(),
		Admin:    admin,
		Username: username,
		Kernel:   NewMutationKernel(revision),
		Svc:      svc,
	}
}

// Handler returns the root handler; mount under the mgmt HTTPS server.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /ui/api/login", s.handleLogin)
	mux.HandleFunc("POST /ui/api/logout", s.handleLogout)
	mux.HandleFunc("GET /ui/api/topology", s.requireSession(s.handleTopology))
	mux.HandleFunc("GET /ui/api/operations/{id}", s.requireSession(s.handleGetOperation))
	mux.HandleFunc("GET /ui/api/links/{id}", s.requireSession(s.handleGetLink))
	mux.HandleFunc("POST /ui/api/links", s.requireSession(s.requireCSRF(s.handleCreateLink)))
	mux.HandleFunc("POST /ui/api/path-preview", s.requireSession(s.handlePathPreview))
	mux.HandleFunc("PATCH /ui/api/nodes/{id}", s.requireSession(s.requireCSRF(s.handleMutation("rename_node"))))
	mux.HandleFunc("POST /ui/api/tokens", s.requireSession(s.requireCSRF(s.handleCreateToken)))
	mux.HandleFunc("POST /ui/api/policies", s.requireSession(s.requireCSRF(s.handleMutation("create_policy"))))
	return AllowlistMiddleware(s.Access, mux)
}

func (s *Server) requireSession(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw := sessionRawFromRequest(r)
		if _, _, ok := s.Sessions.Lookup(raw); !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required", nil, newRequestID())
			return
		}
		next(w, r)
	}
}

func (s *Server) requireCSRF(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw := sessionRawFromRequest(r)
		_, csrf, ok := s.Sessions.Lookup(raw)
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required", nil, newRequestID())
			return
		}
		got := r.Header.Get(csrfHeaderName)
		if got == "" || got != csrf {
			writeError(w, http.StatusForbidden, "csrf_failed", "CSRF token missing or invalid", nil, newRequestID())
			return
		}
		next(w, r)
	}
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "bad json", nil, newRequestID())
		return
	}
	if req.Username != s.Username || !s.Admin.Verify(req.Password) {
		writeError(w, http.StatusUnauthorized, "unauthorized", "invalid credentials", nil, newRequestID())
		return
	}
	old := sessionRawFromRequest(r)
	raw, csrf, err := s.Sessions.Rotate(old, req.Username)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "session create failed", nil, newRequestID())
		return
	}
	setSessionCookie(w, raw)
	writeJSON(w, http.StatusOK, map[string]any{
		"username":   req.Username,
		"csrf_token": csrf,
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.Sessions.Delete(sessionRawFromRequest(r))
	clearSessionCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTopology(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Svc.Topology())
}

func (s *Server) handleGetOperation(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	op, ok := s.Kernel.GetOperation(id)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "operation not found", nil, newRequestID())
		return
	}
	writeJSON(w, http.StatusOK, op)
}

func (s *Server) handleGetLink(w http.ResponseWriter, r *http.Request) {
	var id uint64
	if _, err := fmt.Sscanf(r.PathValue("id"), "%d", &id); err != nil || id == 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "bad link id", nil, newRequestID())
		return
	}
	l, err := s.Svc.GetLink(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "link not found", nil, newRequestID())
		return
	}
	writeJSON(w, http.StatusOK, l)
}

func (s *Server) handleCreateLink(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "read body", nil, newRequestID())
		return
	}
	rev, err := DecodeRevisionBody(body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "bad json", nil, newRequestID())
		return
	}
	op, created, err := s.Kernel.BeginMutation(r, body, rev, "create_secondary_link")
	if err != nil {
		s.writeMutationErr(w, err)
		return
	}
	if created {
		var req struct {
			ListenerNodeID       uint64 `json:"listener_node_id"`
			InitiatorNodeID      uint64 `json:"initiator_node_id"`
			ListenerEndpointHost string `json:"listener_endpoint_host"`
			ListenerWGPort       int    `json:"listener_wg_endpoint_port"`
		}
		_ = json.Unmarshal(body, &req)
		if ms, ok := s.Svc.(*MemoryService); ok && ms.Ops != nil {
			_, _ = ms.Ops.AddSecondaryLink(req.ListenerNodeID, req.InitiatorNodeID, req.ListenerEndpointHost, req.ListenerWGPort)
		}
	}
	writeJSON(w, http.StatusAccepted, op)
}

func (s *Server) handlePathPreview(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SrcNodeID uint64 `json:"src_node_id"`
		DstNodeID uint64 `json:"dst_node_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "bad json", nil, newRequestID())
		return
	}
	writeJSON(w, http.StatusOK, s.Svc.PathPreview(req.SrcNodeID, req.DstNodeID))
}

func (s *Server) handleCreateToken(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "read body", nil, newRequestID())
		return
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "base_snapshot_revision required", nil, newRequestID())
		return
	}
	rev, err := DecodeRevisionBody(body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "bad json", nil, newRequestID())
		return
	}
	op, created, err := s.Kernel.BeginMutation(r, body, rev, "create_token")
	if err != nil {
		s.writeMutationErr(w, err)
		return
	}
	resp := map[string]any{
		"operation_id":           op.ID,
		"state":                  op.State,
		"base_snapshot_revision": op.BaseSnapshotRevision,
		"kind":                   op.Kind,
	}
	// Install command / bundle only on first acceptance (TOFU once).
	if created && s.CreateJoinToken != nil {
		extra, err := s.CreateJoinToken(body)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal", err.Error(), nil, newRequestID())
			return
		}
		for k, v := range extra {
			resp[k] = v
		}
		resp["state"] = "succeeded"
	}
	writeJSON(w, http.StatusAccepted, resp)
}

func (s *Server) handleMutation(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", "read body", nil, newRequestID())
			return
		}
		if len(strings.TrimSpace(string(body))) == 0 {
			writeError(w, http.StatusBadRequest, "invalid_request", "base_snapshot_revision required", nil, newRequestID())
			return
		}
		rev, err := DecodeRevisionBody(body)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", "bad json", nil, newRequestID())
			return
		}
		op, _, err := s.Kernel.BeginMutation(r, body, rev, kind)
		if err != nil {
			s.writeMutationErr(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, op)
	}
}

func (s *Server) writeMutationErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrRevisionConflict):
		writeError(w, http.StatusConflict, "revision_conflict", "snapshot revision mismatch", nil, newRequestID())
	case errors.Is(err, ErrIdempotencyPayloadMismatch):
		writeError(w, http.StatusConflict, "idempotency_payload_mismatch", "Idempotency-Key reused with different body", nil, newRequestID())
	default:
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error(), nil, newRequestID())
	}
}
