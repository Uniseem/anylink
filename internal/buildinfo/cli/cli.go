// Package cli is the shared entrypoint for WireMesh command binaries (T00).
package cli

import (
	"fmt"
	"io"
	"os"

	"github.com/FengYuchen1314/anylink/internal/agent"
	"github.com/FengYuchen1314/anylink/internal/apperror"
	"github.com/FengYuchen1314/anylink/internal/bootstrap"
	"github.com/FengYuchen1314/anylink/internal/buildinfo"
	controlcli "github.com/FengYuchen1314/anylink/internal/control"
)

// Run handles --version and binary-specific subcommands (T03).
func Run(binary string, args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "--version" || args[0] == "-version" || args[0] == "version") {
		if err := buildinfo.WriteVersion(stdout, binary); err != nil {
			_, _ = fmt.Fprintln(stderr, err.Error())
			return 1
		}
		return 0
	}
	switch binary {
	case "wiremesh-control":
		return controlcli.RunControl(args, stdout, stderr)
	case "wiremesh-bootstrap":
		return bootstrap.RunBootstrap(args, stdout, stderr)
	case "wiremesh-agent":
		return agent.RunCLI(args, stdout, stderr)
	default:
		_, _ = fmt.Fprintln(stderr, apperror.NotImplemented)
		return 1
	}
}

// Main wires os.Args into Run.
func Main(binary string) {
	os.Exit(Run(binary, os.Args[1:], os.Stdout, os.Stderr))
}
