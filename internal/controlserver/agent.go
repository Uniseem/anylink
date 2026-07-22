package controlserver

import (
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/security/pki"
	"github.com/FengYuchen1314/anylink/internal/security/sign"
)

func (s *Server) nodeFromRequest(r *http.Request) (domain.NodeID, *x509.Certificate, error) {
	if s.cfg.DisableTLS {
		// Running behind reverse proxy — agent mTLS is not available on this listener.
		return "", nil, errAgentUnauthorized
	}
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

func (s *Server) orchestrator() (*Orchestrator, error) {
	keyPath := filepath.Join(s.cfg.DataDir, "identity", "command_sign.key")
	priv, err := sign.LoadPrivate(keyPath)
	if err != nil {
		if os.IsNotExist(err) {
			// Fresh/partial installs may not have a signing key yet.
			return &Orchestrator{Store: s.cfg.Store}, nil
		}
		return nil, err
	}
	return &Orchestrator{Store: s.cfg.Store, SignKey: priv}, nil
}

func (s *Server) handleAgentHeartbeat(w http.ResponseWriter, r *http.Request) {
	nodeID, _, err := s.nodeFromRequest(r)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req struct {
		AppliedConfigVersion int64                        `json:"applied_config_version"`
		AgentVersion         string                       `json:"agent_version"`
		Health               string                       `json:"health"`
		TransactionPhase     domain.AgentTransactionPhase `json:"transaction_phase"`
		TransactionVersion   int64                        `json:"transaction_version"`
		OperationID          domain.OperationID           `json:"operation_id"`
		LinkHandshakes       []struct {
			PeerNodeID string `json:"peer_node_id"`
		} `json:"link_handshakes"`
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
	orch, err := s.orchestrator()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if req.TransactionPhase != domain.AgentTxNone {
		if err := orch.HandleAgentPhase(ctx, nodeID, req.TransactionPhase, req.TransactionVersion, req.OperationID); err != nil {
			fmt.Fprintln(os.Stderr, "controlserver: HandleAgentPhase:", err)
		}
	}
	lc := &LinkLifecycle{Store: s.cfg.Store}
	for _, hs := range req.LinkHandshakes {
		if hs.PeerNodeID != "" {
			_ = lc.RecordPeerHandshake(ctx, nodeID, domain.NodeID(hs.PeerNodeID), now)
		}
	}
	cmd, err := orch.HeartbeatCommand(ctx, nodeID, req.AppliedConfigVersion, req.TransactionPhase, req.TransactionVersion, req.OperationID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	out := map[string]any{
		"node_state":             node.State,
		"desired_config_version": node.DesiredConfigVersion,
	}
	if cmd != nil && cmd.Action != domain.ConfigCmdNone {
		out["config_command"] = cmd
	} else if node.DesiredConfigVersion > req.AppliedConfigVersion {
		cfg, hash, err := s.cfg.Store.GetNodeConfig(ctx, nodeID, node.DesiredConfigVersion)
		if err == nil && len(cfg) > 0 {
			out["desired_config"] = json.RawMessage(cfg)
			out["config_command"] = &domain.ConfigCommand{
				Action: domain.ConfigCmdApply, ConfigVersion: node.DesiredConfigVersion,
				DesiredConfig: json.RawMessage(cfg), ConfigHash: hash, Signature: orch.signConfig(cfg),
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

var errAgentUnauthorized = domainError("unauthorized")

type domainError string

func (e domainError) Error() string { return string(e) }
