package control

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"anylink/internal/controller/operations"
	"anylink/internal/controller/snapshot"
	"anylink/internal/mgmt/tlsmux"
	"anylink/internal/storage/sqlite"
	"anylink/internal/uiapi"
	"anylink/ui"
)

// RunConfig configures control run.
type RunConfig struct {
	DataDir string
	// ListenAddr overrides identity listen mgmt (host:port). Empty → ":"+ListenMgmt.
	ListenAddr string
	// Shutdown context optional; if nil, waits for SIGINT/SIGTERM.
	BaseContext context.Context
}

// Run starts the management HTTPS server until shutdown (§10 / §30.1).
func Run(cfg RunConfig) error {
	root := cfg.DataDir
	if root == "" {
		root = DefaultDataDir
	}
	cj, err := LoadControlJSON(root)
	if err != nil {
		return err
	}
	adminHash, err := LoadAdminHash(root)
	if err != nil {
		return err
	}

	lock, err := AcquireLock(filepath.Join(root, "control.lock"))
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()

	db, err := sqlite.Open(filepath.Join(root, "control.db"))
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	st := &snapshot.Store{DB: db}
	active, err := st.LoadActive()
	if err != nil {
		return err
	}

	certPEM, err := os.ReadFile(filepath.Join(root, "identity", "control.crt.pem"))
	if err != nil {
		return err
	}
	keyPEM, err := os.ReadFile(filepath.Join(root, "identity", "control.key.pem"))
	if err != nil {
		return err
	}
	caPEM, err := os.ReadFile(filepath.Join(root, "identity", "ca.crt.pem"))
	if err != nil {
		return err
	}
	leaf, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return err
	}
	caPool := x509.NewCertPool()
	if !caPool.AppendCertsFromPEM(caPEM) {
		return fmt.Errorf("control: invalid CA pem")
	}

	httpsCfg := &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{leaf},
		NextProtos:   []string{tlsmux.ALPNH2, tlsmux.ALPNHTTP11},
		ClientAuth:   tls.NoClientCert,
	}
	mtlsCfg := &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{leaf},
		ClientCAs:    caPool,
		ClientAuth:   tls.RequireAndVerifyClientCert,
	}
	listenerTLS, err := tlsmux.NewListenerTLS(tlsmux.Configs{
		Ctl: mtlsCfg, Asset: mtlsCfg, HTTPS: httpsCfg,
	})
	if err != nil {
		return err
	}

	ops := operations.NewStore()
	svc := uiapi.NewMemoryService(ops)
	svc.SetTopology(map[string]any{
		"network_id": active.NetworkID,
		"revision":   active.Revision,
		"nodes":      active.Nodes,
		"links":      active.Links,
	})
	api := uiapi.NewServerWithHash(adminHash, "admin", svc, active.Revision)
	api.Access = accessFromControl(cj)

	dp, err := startDataplane(root, cj)
	if err != nil {
		return err
	}
	defer dp.Close()

	mux := http.NewServeMux()
	mux.Handle("/ui/api/", api.Handler())
	mux.Handle("/ui/", http.StripPrefix("/ui/", http.FileServer(http.FS(ui.Static))))
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true, "network_id": active.NetworkID, "revision": active.Revision,
			"dataplane": dp.Status,
		})
	})

	addr := cfg.ListenAddr
	if addr == "" {
		addr = fmt.Sprintf(":%d", cj.ListenMgmt)
	}
	ln, err := tls.Listen("tcp", addr, listenerTLS)
	if err != nil {
		return err
	}
	defer func() { _ = ln.Close() }()

	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	ctx := cfg.BaseContext
	if ctx == nil {
		var stop context.CancelFunc
		ctx, stop = signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ln)
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		<-errCh
		return nil
	case err := <-errCh:
		if err == http.ErrServerClosed {
			return nil
		}
		return err
	}
}

func accessFromControl(cj *ControlJSON) uiapi.AccessConfig {
	cfg := uiapi.DefaultAccessConfig()
	var allow []netip.Prefix
	for _, s := range cj.UIAllowlist {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			continue
		}
		allow = append(allow, p)
	}
	if len(allow) > 0 {
		cfg.AllowCIDRs = allow
	}
	var proxies []netip.Prefix
	for _, s := range cj.TrustedProxy {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			continue
		}
		proxies = append(proxies, p)
	}
	cfg.TrustedProxies = proxies
	return cfg
}
