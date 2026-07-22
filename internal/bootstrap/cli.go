package bootstrap

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/FengYuchen1314/anylink/internal/apperror"
)

// RunBootstrap handles wiremesh-bootstrap subcommands.
func RunBootstrap(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: wiremesh-bootstrap node-install")
		return 1
	}
	switch args[0] {
	case "node-install":
		return runNodeInstall(args[1:], stdout, stderr)
	default:
		_, _ = fmt.Fprintln(stderr, apperror.NotImplemented)
		return 1
	}
}

func runNodeInstall(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("node-install", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir := fs.String("data-dir", DefaultDataDir, "node data directory")
	nodeName := fs.String("name", "", "node display name")
	bundlePath := fs.String("bundle", "", "join bundle JSON file (default stdin)")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	var bundle []byte
	var err error
	if *bundlePath != "" {
		bundle, err = os.ReadFile(*bundlePath)
	} else {
		bundle, err = io.ReadAll(os.Stdin)
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 1
	}
	res, err := NodeInstall(InstallConfig{DataDir: *dataDir, Bundle: bundle, NodeName: *nodeName})
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "node_id=%s transport_ip=%s state=%s\n", res.NodeID, res.TransportIP, res.State)
	return 0
}
