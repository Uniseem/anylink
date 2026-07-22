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
	listenHost := fs.String("listen-host", "localhost", "HTTPS listen host")
	listenPort := fs.Int("listen-port", 8443, "HTTPS listen port")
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
		DataDir: *dataDir, ListenHost: *listenHost, ListenPort: *listenPort, AdminPassword: pass,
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
	listenHost := fs.String("listen-host", "localhost", "HTTPS listen host")
	listenPort := fs.Int("listen-port", 8443, "HTTPS listen port")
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
	if err := Install(InitConfig{
		DataDir: *dataDir, ListenHost: *listenHost, ListenPort: *listenPort, AdminPassword: pass,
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
	disableTLS := fs.Bool("disable-tls", false, "serve plain HTTP instead of HTTPS (for reverse proxy setups)")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	if err := Run(RunConfig{DataDir: *dataDir, ListenAddr: *listenAddr, DisableTLS: *disableTLS}); err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 1
	}
	return 0
}
