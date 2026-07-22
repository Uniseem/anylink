package control

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/FengYuchen1314/anylink/internal/apperror"
)

// RunControl handles wiremesh-control subcommands.
func RunControl(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: wiremesh-control init|install|run")
		return 1
	}
	switch args[0] {
	case "init":
		return runControlInit(args[1:], stderr)
	case "install":
		return runControlInstall(args[1:], stderr)
	case "run":
		return runControlRun(args[1:], stderr)
	default:
		_, _ = fmt.Fprintln(stderr, apperror.NotImplemented)
		return 1
	}
}

func runControlInit(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir := fs.String("data-dir", DefaultDataDir, "controller data directory")
	listenHost := fs.String("listen-host", "localhost", "legacy public HTTPS host (prefer --public-url)")
	listenPort := fs.Int("listen-port", 8443, "local HTTPS listen port")
	publicURL := fs.String("public-url", "", "public HTTPS URL used by agents")
	assetDir := fs.String("asset-dir", "", "directory containing node release assets")
	adminPass := fs.String("admin-password", "", "admin password for join token API")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	pass := *adminPass
	if pass == "" {
		pass = os.Getenv("WIREMESH_ADMIN_PASSWORD")
	}
	if pass == "" {
		_, _ = fmt.Fprintln(stderr, "control: --admin-password or WIREMESH_ADMIN_PASSWORD required")
		return 1
	}
	if err := Init(InitConfig{
		DataDir: *dataDir, ListenHost: *listenHost, ListenPort: *listenPort,
		PublicURL: *publicURL, AdminPassword: pass, AssetDir: *assetDir,
	}); err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 1
	}
	return 0
}

func runControlInstall(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir := fs.String("data-dir", DefaultDataDir, "controller data directory")
	listenHost := fs.String("listen-host", "localhost", "legacy public HTTPS host (prefer --public-url)")
	listenPort := fs.Int("listen-port", 8443, "local HTTPS listen port")
	publicURL := fs.String("public-url", "", "public HTTPS URL used by agents")
	assetDir := fs.String("asset-dir", "", "directory containing all node release assets")
	serviceBinary := fs.String("service-binary", "", "wiremesh-control path used by systemd")
	serviceUser := fs.String("service-user", "", "system user for the controller service")
	listenAddr := fs.String("listen", "", "local HTTPS listen address")
	proxyListen := fs.String("proxy-listen", "", "optional local plain-HTTP UI/API listener for a reverse proxy")
	adminPass := fs.String("admin-password", "", "admin password for join token API")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	pass := *adminPass
	if pass == "" {
		pass = os.Getenv("WIREMESH_ADMIN_PASSWORD")
	}
	if err := Install(InitConfig{
		DataDir: *dataDir, ListenHost: *listenHost, ListenPort: *listenPort,
		PublicURL: *publicURL, AdminPassword: pass, AssetDir: *assetDir, RequireAssets: true,
		ServiceBinary: *serviceBinary, ServiceUser: *serviceUser,
		ListenAddr: *listenAddr, ProxyListen: *proxyListen,
	}); err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 1
	}
	return 0
}

func runControlRun(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir := fs.String("data-dir", DefaultDataDir, "controller data directory")
	listenAddr := fs.String("listen", "", "listen address (default :listen-port from identity)")
	proxyListen := fs.String("proxy-listen", "", "optional loopback plain-HTTP UI/API listener for a reverse proxy")
	disableTLS := fs.Bool("disable-tls", false, "deprecated and unsafe; use --proxy-listen")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	if *disableTLS {
		_, _ = fmt.Fprintln(stderr, "control: --disable-tls breaks agent mTLS and is no longer supported; use --proxy-listen 127.0.0.1:8080")
		return 1
	}
	if err := Run(RunConfig{DataDir: *dataDir, ListenAddr: *listenAddr, ProxyListen: *proxyListen}); err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 1
	}
	return 0
}
