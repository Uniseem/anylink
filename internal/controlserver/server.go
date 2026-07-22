// Package controlserver hosts WireMesh controller HTTPS API (T03).
package controlserver

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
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
	"github.com/FengYuchen1314/anylink/internal/join"
	"github.com/FengYuchen1314/anylink/internal/security/password"
	"github.com/FengYuchen1314/anylink/internal/security/pki"
	"github.com/FengYuchen1314/anylink/internal/security/sign"
	"github.com/FengYuchen1314/anylink/internal/storage/repository"
)

// Identity holds controller metadata needed by the HTTP API.
type Identity struct {
	NetworkID  string
	ListenHost string
	ListenPort int
}

// Config configures the HTTP server.
type Config struct {
	DataDir    string
	Identity   Identity
	Admin      password.Hash
	Store      *repository.Store
	ListenAddr string
	CACertPEM  []byte
	CAKeyPEM   []byte
	LeafCert   tls.Certificate
	CmdPub     []byte
	DisableTLS bool
}

// Server is the controller HTTPS server.
type Server struct {
	cfg Config
}

func New(cfg Config) *Server { return &Server{cfg: cfg} }

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /bootstrap/{arch}", s.handleBootstrap)
	mux.HandleFunc("POST /api/v1/join-tokens", s.handleCreateJoinToken)
	mux.HandleFunc("POST /api/v1/agent/register", s.handleAgentRegister)
	mux.HandleFunc("POST /api/v1/agent/heartbeat", s.handleAgentHeartbeat)
	mux.HandleFunc("GET /api/v1/nodes", s.handleListNodes)
	mux.HandleFunc("GET /api/v1/nodes/{id}", s.handleGetNode)
	mux.HandleFunc("GET /api/v1/nodes/{id}/configs", s.handleListNodeConfigs)
	mux.HandleFunc("PATCH /api/v1/nodes/{id}", s.handlePatchNode)
	mux.HandleFunc("DELETE /api/v1/nodes/{id}", s.handleDeleteNode)
	mux.HandleFunc("GET /api/v1/physical-links", s.handleListPhysicalLinks)
	mux.HandleFunc("GET /api/v1/physical-links/{id}", s.handleGetPhysicalLink)
	mux.HandleFunc("POST /api/v1/physical-links", s.handleCreatePhysicalLink)
	mux.HandleFunc("PATCH /api/v1/physical-links/{id}/endpoint", s.handlePatchPhysicalLinkEndpoint)
	mux.HandleFunc("POST /api/v1/physical-links/{id}/prepare", s.handlePreparePhysicalLink)
	mux.HandleFunc("DELETE /api/v1/physical-links/{id}", s.handleDeletePhysicalLink)
	mux.HandleFunc("GET /api/v1/logical-networks", s.handleListLogicalNetworks)
	mux.HandleFunc("GET /api/v1/logical-networks/{id}", s.handleGetLogicalNetwork)
	mux.HandleFunc("POST /api/v1/logical-networks", s.handleCreateLogicalNetwork)
	mux.HandleFunc("POST /api/v1/logical-networks/validate-tree", s.handleValidateTree)
	mux.HandleFunc("POST /api/v1/logical-networks/{id}/activate", s.handleActivateLogicalNetwork)
	mux.HandleFunc("POST /api/v1/logical-networks/{id}/simulate", s.handleSimulateLogicalNetwork)
	mux.HandleFunc("POST /api/v1/logical-networks/{id}/add-leaf", s.handleAddLeafLogicalNetwork)
	mux.HandleFunc("POST /api/v1/logical-networks/{id}/remove-leaf", s.handleRemoveLeafLogicalNetwork)
	mux.HandleFunc("DELETE /api/v1/logical-networks/{id}", s.handleDeleteLogicalNetwork)
	mux.HandleFunc("GET /api/v1/controller-endpoints", s.handleListControllerEndpoints)
	mux.HandleFunc("POST /api/v1/controller-endpoints", s.handleCreateControllerEndpoint)
	mux.HandleFunc("POST /api/v1/controller-endpoints/{id}/validate", s.handleValidateControllerEndpoint)
	mux.HandleFunc("POST /api/v1/controller-endpoints/{id}/promote", s.handlePromoteControllerEndpoint)
	mux.HandleFunc("POST /api/v1/controller-endpoints/{id}/retire", s.handleRetireControllerEndpoint)
	mux.HandleFunc("GET /api/v1/status", s.handleStatus)
	mux.HandleFunc("GET /api/v1/alerts", s.handleAlerts)
	mux.HandleFunc("GET /api/v1/metrics", s.handleMetrics)
	mux.HandleFunc("GET /api/v1/audit-events", s.handleListAudit)
	mux.HandleFunc("GET /api/v1/operations", s.handleListOperations)
	mux.HandleFunc("GET /api/v1/operations/{id}", s.handleGetOperationDetail)
	mux.HandleFunc("POST /api/v1/operations/{id}/rollback", s.handleRollbackOperation)
	mux.HandleFunc("GET /api/v1/releases/{slot}", s.handleGetRelease)
	mux.HandleFunc("POST /api/v1/releases/{slot}", s.handlePublishRelease)
	mux.HandleFunc("GET /assets/agent/{arch}", s.handleGetAgentAsset)
	mux.Handle("/", webUIHandler())
	return mux
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "network_id": s.cfg.Identity.NetworkID})
}

func (s *Server) handleBootstrap(w http.ResponseWriter, r *http.Request) {
	arch := r.PathValue("arch")
	path := filepath.Join(s.cfg.DataDir, "assets", "wiremesh-bootstrap-"+arch)
	b, err := os.ReadFile(path)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	sum := sha256.Sum256(b)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("ETag", `"sha256:`+hex.EncodeToString(sum[:])+`"`)
	_, _ = w.Write(b)
}

func (s *Server) handleCreateJoinToken(w http.ResponseWriter, r *http.Request) {
	if !s.checkAdmin(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ctx := r.Context()
	endpoints, _ := s.cfg.Store.ListControllerEndpoints(ctx)
	var urls []string
	for _, ep := range endpoints {
		if ep.State.IsUsableByAgent() || ep.State == domain.EndpointCandidate {
			urls = append(urls, ep.BaseURL())
		}
	}
	if len(urls) == 0 {
		urls = []string{fmt.Sprintf("https://%s:%d", s.cfg.Identity.ListenHost, s.cfg.Identity.ListenPort)}
	}
	arch := r.URL.Query().Get("arch")
	switch arch {
	case "linux-amd64", "linux-arm64":
	case "amd64":
		arch = "linux-amd64"
	case "arm64":
		arch = "linux-arm64"
	default:
		arch = "linux-amd64"
	}
	blob, _ := os.ReadFile(filepath.Join(s.cfg.DataDir, "assets", "wiremesh-bootstrap-"+arch))
	bootstrapSHA := sha256Hex(blob)
	caFP := pki.FingerprintSHA256(s.cfg.CACertPEM)
	pub, err := sign.LoadPublic(filepath.Join(s.cfg.DataDir, "identity", "command_sign.pub"))
	if err != nil {
		http.Error(w, "command signing public key unavailable", http.StatusInternalServerError)
		return
	}
	res, err := join.IssueToken(s.cfg.Identity.NetworkID, urls, caFP, sign.PublicBase64URL(pub), bootstrapSHA, join.DefaultTokenTTL)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	now := time.Now().UTC()
	if err := s.cfg.Store.InsertJoinToken(ctx, nil, repository.JoinTokenRow{
		ID: res.TokenID, TokenHash: res.TokenHash, Nonce: res.Nonce,
		ExpiresAt: res.ExpiresAt, State: "pending", CreatedAt: now,
	}); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"token_id": res.TokenID, "expires_at": res.ExpiresAt.Format(time.RFC3339),
		"install_command": res.InstallCommand, "bundle": res.Bundle,
	})
}

func (s *Server) handleAgentRegister(w http.ResponseWriter, r *http.Request) {
	var req struct {
		JoinToken    string `json:"join_token"`
		Nonce        string `json:"nonce"`
		NodeName     string `json:"node_name"`
		WGPublicKey  string `json:"wg_public_key"`
		WGListenPort int    `json:"wg_listen_port"`
		CSRPEM       string `json:"csr_pem"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if req.JoinToken == "" || req.WGPublicKey == "" || req.CSRPEM == "" {
		http.Error(w, apperror.NotImplemented, http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	now := time.Now().UTC()
	hash := join.HashToken(req.JoinToken)
	row, err := s.cfg.Store.ClaimJoinToken(ctx, nil, hash, now)
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	if req.Nonce != "" && req.Nonce != row.Nonce {
		http.Error(w, "nonce mismatch", http.StatusForbidden)
		return
	}
	nodeID := domain.NodeID("node-" + uuid.NewString())
	port := uint16(51820)
	if req.WGListenPort > 0 {
		port = uint16(req.WGListenPort)
	}
	name := req.NodeName
	if name == "" {
		name = string(nodeID)
	}
	// Sign before allocating transport / claiming token so crypto failures do not burn pool.
	certPEM, err := pki.SignCSR(s.cfg.CACertPEM, s.cfg.CAKeyPEM, s.cfg.Identity.NetworkID, string(nodeID), []byte(req.CSRPEM))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	in := repository.RegisterNodeInput{
		NodeID: nodeID, Name: name,
		WGPublicKey: req.WGPublicKey, WGListenPort: port,
		State: domain.NodeOnlineUnlinked, Now: now,
	}
	if err := s.cfg.Store.RegisterNode(ctx, in, row.ID); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	node, err := s.cfg.Store.GetNode(ctx, nodeID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	transport := node.TransportIP
	endpoints, _ := s.cfg.Store.ListControllerEndpoints(ctx)
	var urls []string
	for _, ep := range endpoints {
		if ep.State.IsUsableByAgent() {
			urls = append(urls, ep.BaseURL())
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"node_id": nodeID, "transport_ip": transport,
		"node_cert_pem":        string(certPEM),
		"network_ca_pem":       string(s.cfg.CACertPEM),
		"controller_endpoints": urls,
		"state":                domain.NodeOnlineUnlinked,
	})
}

func (s *Server) checkAdmin(r *http.Request) bool {
	auth := r.Header.Get("Authorization")
	const p = "Bearer "
	if !strings.HasPrefix(auth, p) {
		return false
	}
	return s.cfg.Admin.Verify(strings.TrimPrefix(auth, p))
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		fmt.Fprintln(os.Stderr, "controlserver: writeJSON encode:", err)
	}
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ServerTLSConfig returns HTTPS settings with optional agent client cert verification.
func (s *Server) ServerTLSConfig() *tls.Config {
	pool, _ := ClientCAPool(s.cfg.CACertPEM)
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{s.cfg.LeafCert},
		ClientAuth:   tls.VerifyClientCertIfGiven,
		ClientCAs:    pool,
	}
}

// ListenAndServe starts TLS HTTPS until ctx cancelled.
// When DisableTLS is set, serves plain HTTP (for reverse proxy setups).
func (s *Server) ListenAndServe(ctx context.Context, addr string) error {
	if addr == "" {
		addr = s.cfg.ListenAddr
	}
	var ln net.Listener
	var err error
	if s.cfg.DisableTLS {
		ln, err = net.Listen("tcp", addr)
	} else {
		ln, err = tls.Listen("tcp", addr, s.ServerTLSConfig())
	}
	if err != nil {
		return err
	}
	return s.ServeListener(ctx, ln)
}

// ServeListener serves HTTPS on an existing TLS listener (tests).
func (s *Server) ServeListener(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()
	select {
	case <-ctx.Done():
		shCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shCtx)
		<-errCh
		return nil
	case err := <-errCh:
		if err == http.ErrServerClosed {
			return nil
		}
		return err
	}
}

// LoadTLSCert reads control leaf key pair with network CA appended for client pin verification.
func LoadTLSCert(root string) (tls.Certificate, error) {
	certPEM, err := os.ReadFile(filepath.Join(root, "identity", "control.crt.pem"))
	if err != nil {
		return tls.Certificate{}, err
	}
	keyPEM, err := os.ReadFile(filepath.Join(root, "identity", "control.key.pem"))
	if err != nil {
		return tls.Certificate{}, err
	}
	caPEM, err := os.ReadFile(filepath.Join(root, "identity", "ca.crt.pem"))
	if err != nil {
		return tls.Certificate{}, err
	}
	return TLSCertWithChain(certPEM, keyPEM, caPEM)
}

// TLSCertWithChain builds a server cert that includes the issuing CA in the TLS chain.
func TLSCertWithChain(certPEM, keyPEM, caPEM []byte) (tls.Certificate, error) {
	leaf, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return tls.Certificate{}, err
	}
	caBlock, _ := pem.Decode(caPEM)
	if caBlock == nil {
		return tls.Certificate{}, fmt.Errorf("controlserver: bad ca pem")
	}
	leaf.Certificate = append(leaf.Certificate, caBlock.Bytes)
	return leaf, nil
}

// ClientCAPool builds pool from network CA for agent mTLS (T04).
func ClientCAPool(caPEM []byte) (*x509.CertPool, error) {
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, fmt.Errorf("bad ca pem")
	}
	return pool, nil
}
