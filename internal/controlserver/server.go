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
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/FengYuchen1314/anylink/internal/domain"
	"github.com/FengYuchen1314/anylink/internal/join"
	"github.com/FengYuchen1314/anylink/internal/security/password"
	"github.com/FengYuchen1314/anylink/internal/security/pki"
	"github.com/FengYuchen1314/anylink/internal/security/sign"
	"github.com/FengYuchen1314/anylink/internal/storage/repository"
	"github.com/FengYuchen1314/anylink/internal/wgmanager"
)

// Identity holds controller metadata needed by the HTTP API.
type Identity struct {
	NetworkID  string
	ListenHost string
	ListenPort int
	PublicURL  string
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
}

// Server is the controller HTTPS server.
type Server struct {
	cfg        Config
	certMu     sync.RWMutex
	leaf       tls.Certificate
	endpointMu sync.Mutex
}

func New(cfg Config) *Server { return &Server{cfg: cfg, leaf: cfg.LeafCert} }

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
	publicURL := s.cfg.Identity.PublicURL
	if s.cfg.Store != nil {
		if endpoints, err := s.cfg.Store.ListControllerEndpoints(context.Background()); err == nil {
			for _, endpoint := range endpoints {
				if endpoint.State == domain.EndpointActivePrimary {
					publicURL = endpoint.BaseURL()
					break
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "network_id": s.cfg.Identity.NetworkID,
		"public_url": publicURL, "agent_transport": "https-mtls",
	})
}

func (s *Server) handleBootstrap(w http.ResponseWriter, r *http.Request) {
	arch := r.PathValue("arch")
	if !validReleaseArch(arch) {
		http.NotFound(w, r)
		return
	}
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
		if ep.State.IsUsableByAgent() {
			urls = append(urls, ep.BaseURL())
		}
	}
	if len(urls) == 0 {
		fallback := s.cfg.Identity.PublicURL
		if fallback == "" {
			fallback = domain.ControllerEndpoint{Scheme: "https", Host: s.cfg.Identity.ListenHost, Port: uint16(s.cfg.Identity.ListenPort)}.BaseURL()
		}
		urls = []string{fallback}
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
	blob, err := os.ReadFile(filepath.Join(s.cfg.DataDir, "assets", "wiremesh-bootstrap-"+arch))
	if err != nil || len(blob) == 0 {
		http.Error(w, "bootstrap release asset unavailable", http.StatusServiceUnavailable)
		return
	}
	bootstrapSHA := sha256Hex(blob)
	caFP := pki.FingerprintSHA256(s.cfg.CACertPEM)
	pub, err := sign.LoadPublic(filepath.Join(s.cfg.DataDir, "identity", "command_sign.pub"))
	if err != nil {
		http.Error(w, "command signing public key unavailable", http.StatusInternalServerError)
		return
	}
	res, err := join.IssueTokenForArch(s.cfg.Identity.NetworkID, urls, caFP, sign.PublicBase64URL(pub), bootstrapSHA, arch, join.DefaultTokenTTL)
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
	if req.JoinToken == "" || req.Nonce == "" || req.WGPublicKey == "" || req.CSRPEM == "" || req.WGListenPort < 0 || req.WGListenPort > 65535 {
		http.Error(w, "incomplete or invalid registration request", http.StatusBadRequest)
		return
	}
	wgKey, err := wgmanager.ParsePublicKey(req.WGPublicKey)
	if err != nil {
		http.Error(w, "invalid WireGuard public key", http.StatusBadRequest)
		return
	}
	req.WGPublicKey = wgKey.String()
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
	name := strings.TrimSpace(req.NodeName)
	if name == "" {
		name = string(nodeID)
	}
	if len(name) > 128 || strings.IndexFunc(name, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
		http.Error(w, "invalid node name", http.StatusBadRequest)
		return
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

func validReleaseArch(arch string) bool {
	return arch == "linux-amd64" || arch == "linux-arm64"
}

// ServerTLSConfig returns HTTPS settings with optional agent client cert verification.
func (s *Server) ServerTLSConfig() *tls.Config {
	pool, _ := ClientCAPool(s.cfg.CACertPEM)
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			s.certMu.RLock()
			defer s.certMu.RUnlock()
			leaf := s.leaf
			return &leaf, nil
		},
		ClientAuth: tls.VerifyClientCertIfGiven,
		ClientCAs:  pool,
	}
}

// reissueControllerCertificate expands the live server certificate to cover a
// newly introduced controller endpoint. The CA is retained, so enrolled agents
// do not need to rotate trust material. New TLS handshakes use the certificate
// immediately and the pair is persisted for the next service restart.
func (s *Server) reissueControllerCertificate(hosts []string) error {
	s.certMu.Lock()
	defer s.certMu.Unlock()
	certPEM, keyPEM, err := pki.ReissueControllerCertificateForHosts(
		s.cfg.CACertPEM, s.cfg.CAKeyPEM, s.cfg.Identity.NetworkID, hosts,
	)
	if err != nil {
		return err
	}
	leaf, err := TLSCertWithChain(certPEM, keyPEM, s.cfg.CACertPEM)
	if err != nil {
		return err
	}
	identityDir := filepath.Join(s.cfg.DataDir, "identity")
	if err := writeCertificatePair(identityDir, certPEM, keyPEM); err != nil {
		return err
	}
	s.leaf = leaf
	return nil
}

func writeCertificatePair(identityDir string, certPEM, keyPEM []byte) error {
	certPath := filepath.Join(identityDir, "control.crt.pem")
	keyPath := filepath.Join(identityDir, "control.key.pem")
	_, certErr := os.ReadFile(certPath)
	oldKey, keyErr := os.ReadFile(keyPath)
	if certErr != nil || keyErr != nil {
		return fmt.Errorf("controlserver: read existing controller certificate: cert=%v key=%v", certErr, keyErr)
	}
	if err := writeServerFileAtomic(keyPath, keyPEM, 0o600); err != nil {
		return fmt.Errorf("controlserver: persist controller key: %w", err)
	}
	if err := writeServerFileAtomic(certPath, certPEM, 0o600); err != nil {
		_ = writeServerFileAtomic(keyPath, oldKey, 0o600)
		return fmt.Errorf("controlserver: persist controller certificate: %w", err)
	}
	return nil
}

func writeServerFileAtomic(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".wiremesh-server-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	ok := false
	defer func() {
		_ = tmp.Close()
		if !ok {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	ok = true
	return nil
}

// ListenAndServe starts the native mTLS-capable HTTPS listener until ctx is cancelled.
func (s *Server) ListenAndServe(ctx context.Context, addr string) error {
	if addr == "" {
		addr = s.cfg.ListenAddr
	}
	ln, err := tls.Listen("tcp", addr, s.ServerTLSConfig())
	if err != nil {
		return err
	}
	return s.ServeListener(ctx, ln)
}

// ListenAndServeWithProxy keeps agent traffic on native HTTPS/mTLS while
// optionally exposing a loopback-only plain HTTP listener for nginx/Lucky UI
// reverse proxying. Agent and release paths are never served on the proxy port.
func (s *Server) ListenAndServeWithProxy(ctx context.Context, addr, proxyAddr string) error {
	if proxyAddr == "" {
		return s.ListenAndServe(ctx, addr)
	}
	if err := validateLoopbackListen(proxyAddr); err != nil {
		return err
	}
	if addr == "" {
		addr = s.cfg.ListenAddr
	}
	tlsLn, err := tls.Listen("tcp", addr, s.ServerTLSConfig())
	if err != nil {
		return err
	}
	proxyLn, err := net.Listen("tcp", proxyAddr)
	if err != nil {
		_ = tlsLn.Close()
		return err
	}
	return s.serveTargets(ctx, []serveTarget{
		{listener: tlsLn, handler: s.Handler()},
		{listener: proxyLn, handler: s.ProxyHandler()},
	})
}

func validateLoopbackListen(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("controlserver: invalid proxy listen address %q: %w", addr, err)
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("controlserver: proxy listener must bind to loopback, got %q", addr)
	}
	return nil
}

func (s *Server) ProxyHandler() http.Handler {
	native := s.Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, prefix := range []string{"/api/v1/agent/", "/bootstrap/", "/assets/agent/", "/api/v1/releases/"} {
			if strings.HasPrefix(r.URL.Path, prefix) {
				http.NotFound(w, r)
				return
			}
		}
		native.ServeHTTP(w, r)
	})
}

type serveTarget struct {
	listener net.Listener
	handler  http.Handler
}

func (s *Server) serveTargets(ctx context.Context, targets []serveTarget) error {
	servers := make([]*http.Server, 0, len(targets))
	errCh := make(chan error, len(targets))
	for _, target := range targets {
		srv := &http.Server{
			Handler: target.handler, ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second,
			IdleTimeout: 90 * time.Second, MaxHeaderBytes: 1 << 20,
		}
		servers = append(servers, srv)
		go func(srv *http.Server, ln net.Listener) { errCh <- srv.Serve(ln) }(srv, target.listener)
	}
	select {
	case <-ctx.Done():
		shCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, srv := range servers {
			_ = srv.Shutdown(shCtx)
		}
		for range servers {
			<-errCh
		}
		return nil
	case err := <-errCh:
		for _, srv := range servers {
			_ = srv.Close()
		}
		if err == http.ErrServerClosed {
			return nil
		}
		return err
	}
}

// ServeListener serves HTTPS on an existing TLS listener (tests).
func (s *Server) ServeListener(ctx context.Context, ln net.Listener) error {
	return s.serveTargets(ctx, []serveTarget{{listener: ln, handler: s.Handler()}})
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
