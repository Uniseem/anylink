package control

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/FengYuchen1314/anylink/internal/controlserver"
	"github.com/FengYuchen1314/anylink/internal/storage/repository"
	"github.com/FengYuchen1314/anylink/internal/storage/sqlite"
)

// RunConfig configures control run.
type RunConfig struct {
	DataDir     string
	ListenAddr  string
	ProxyListen string
	BaseContext context.Context
}

// Run starts HTTPS controller API (§7 / T03).
func Run(cfg RunConfig) error {
	root := cfg.DataDir
	if root == "" {
		root = DefaultDataDir
	}
	id, err := LoadIdentity(root)
	if err != nil {
		return err
	}
	admin, err := LoadAdminHash(root)
	if err != nil {
		return err
	}
	caPEM, err := os.ReadFile(filepath.Join(root, "identity", "ca.crt.pem"))
	if err != nil {
		return err
	}
	caKeyPEM, err := os.ReadFile(filepath.Join(root, "identity", "ca.key.pem"))
	if err != nil {
		return err
	}
	leaf, err := controlserver.LoadTLSCert(root)
	if err != nil {
		return err
	}
	db, err := sqlite.Open(filepath.Join(root, "control.db"))
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	st := repository.New(db)
	addr := cfg.ListenAddr
	if addr == "" {
		addr = fmt.Sprintf(":%d", id.ListenPort)
	}
	srv := controlserver.New(controlserver.Config{
		DataDir: root,
		Identity: controlserver.Identity{
			NetworkID: id.NetworkID, ListenHost: id.ListenHost,
			ListenPort: id.ListenPort, PublicURL: id.PublicURL,
		},
		Admin: admin, Store: st,
		ListenAddr: addr, CACertPEM: caPEM, CAKeyPEM: caKeyPEM, LeafCert: leaf,
	})
	ctx := cfg.BaseContext
	if ctx == nil {
		var stop context.CancelFunc
		ctx, stop = signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
	}
	return srv.ListenAndServeWithProxy(ctx, addr, cfg.ProxyListen)
}
