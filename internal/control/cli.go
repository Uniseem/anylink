package control

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

// RunCLI dispatches `control init|run` subcommands. Returns process exit code.
func RunCLI(args []string, stdout, stderr io.Writer) int {
	if len(args) < 1 {
		_, _ = fmt.Fprintln(stderr, "usage: anylink control <init|run> [flags]")
		return 2
	}
	switch args[0] {
	case "init":
		return cliInit(args[1:], stdout, stderr)
	case "run":
		return cliRun(args[1:], stdout, stderr)
	default:
		_, _ = fmt.Fprintf(stderr, "unknown control subcommand %q\n", args[0])
		return 2
	}
}

func cliInit(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("control init", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var cfg InitConfig
	var allowlist, proxies, passFile string
	fs.StringVar(&cfg.DataDir, "data-dir", DefaultDataDir, "control data directory")
	fs.StringVar(&cfg.EndpointHost, "endpoint-host", "", "external endpoint host")
	fs.IntVar(&cfg.WGPort, "wg-port", 51820, "external WG endpoint port")
	fs.IntVar(&cfg.MgmtPort, "mgmt-port", 8443, "external mgmt endpoint port")
	fs.IntVar(&cfg.ListenWG, "listen-wg", 51820, "local WG listen port")
	fs.IntVar(&cfg.ListenMgmt, "listen-mgmt", 8443, "local mgmt listen port")
	fs.StringVar(&cfg.NetworkName, "network-name", "", "network display name")
	fs.StringVar(&cfg.AdminPassword, "admin-password", "", "admin password (min 12 chars)")
	fs.StringVar(&passFile, "admin-password-file", "", "read admin password from file")
	fs.StringVar(&cfg.OverlayCIDR, "overlay-cidr", "198.18.0.0/16", "overlay CIDR")
	fs.StringVar(&cfg.TransportCIDR, "transport-cidr", "198.19.0.0/16", "transport CIDR")
	fs.IntVar(&cfg.OverlayMTU, "overlay-mtu", 1280, "overlay MTU")
	fs.IntVar(&cfg.MaxNodes, "max-nodes", 200, "max supported nodes")
	fs.StringVar(&allowlist, "ui-allowlist", "127.0.0.1/32,::1/128", "comma-separated UI source CIDRs")
	fs.StringVar(&proxies, "trusted-proxy", "", "comma-separated trusted proxy CIDRs")
	fs.BoolVar(&cfg.WriteSystemdUnit, "write-systemd-unit", false, "write systemd unit file")
	fs.StringVar(&cfg.SystemdUnitPath, "systemd-unit-path", "", "systemd unit path")
	fs.StringVar(&cfg.BinaryPath, "binary-path", "", "path to anylink binary for ExecStart")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if passFile != "" {
		b, err := os.ReadFile(passFile)
		if err != nil {
			_, _ = fmt.Fprintln(stderr, err.Error())
			return 1
		}
		cfg.AdminPassword = strings.TrimSpace(string(b))
	}
	cfg.UIAllowlist = splitCSV(allowlist)
	cfg.TrustedProxy = splitCSV(proxies)
	if err := Init(cfg); err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "initialized control data dir %s\n", cfg.DataDir)
	return 0
}

func cliRun(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("control run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var dataDir, listen string
	fs.StringVar(&dataDir, "data-dir", DefaultDataDir, "control data directory")
	fs.StringVar(&listen, "listen", "", "override listen address (host:port)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	_, _ = fmt.Fprintf(stdout, "anylink control run data-dir=%s\n", dataDir)
	if err := Run(RunConfig{DataDir: dataDir, ListenAddr: listen}); err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 1
	}
	return 0
}

func splitCSV(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
