package controlserver

import (
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/security/pki"
)

func (s *Server) nodeFromRequest(r *http.Request) (domain.NodeID, *x509.Certificate, error) {
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return "", nil, errAgentUnauthorized
	}
	cert := r.TLS.PeerCertificates[0]
	nodeID, err := pki.NodeIDFromCert(cert, s.cfg.Identity.NetworkID)
	if err != nil {
		return "", nil, errAgentUnauthorized
	}
	return domain.NodeID(nodeID), cert, nil
}

func (s *Server) handleAgentHeartbeat(w http.ResponseWriter, r *http.Request) {
	nodeID, _, err := s.nodeFromRequest(r)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req struct {
		AppliedConfigVersion int64  `json:"applied_config_version"`
		AgentVersion         string `json:"agent_version"`
		Health               string `json:"health"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	now := time.Now().UTC()
	if err := s.cfg.Store.RecordHeartbeat(ctx, nodeID, req.AppliedConfigVersion, req.AgentVersion, now); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	node, err := s.cfg.Store.GetNode(ctx, nodeID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if baseline, err := s.cfg.Store.EnsureBaselineDesiredConfig(ctx, node); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	} else if baseline != nil {
		node = &domain.Node{
			ID: node.ID, Name: node.Name, TransportIP: node.TransportIP,
			WGPublicKey: node.WGPublicKey, WGListenPort: node.WGListenPort,
			State: node.State, DesiredConfigVersion: baseline.ConfigVersion,
			AppliedConfigVersion: node.AppliedConfigVersion,
		}
	}
	var desired json.RawMessage
	if node.DesiredConfigVersion > 0 {
		cfg, _, err := s.cfg.Store.GetNodeConfig(ctx, nodeID, node.DesiredConfigVersion)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if len(cfg) > 0 {
			desired = cfg
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"node_state":             node.State,
		"desired_config_version": node.DesiredConfigVersion,
		"desired_config":         desired,
	})
}

var errAgentUnauthorized = domainError("unauthorized")

type domainError string

func (e domainError) Error() string { return string(e) }
