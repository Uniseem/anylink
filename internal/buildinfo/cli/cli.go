package cli

import (
	"fmt"
	"io"
	"os"

	bootstrapcli "anylink/internal/bootstrap/cli"
	"anylink/internal/buildinfo"
	"anylink/internal/control"
)

const NotImplemented = "not_implemented"

// Run is the shared entrypoint. anylink supports control init|run; bootstrap supports install.
func Run(binary string, args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "--version" || args[0] == "-version" || args[0] == "version") {
		if err := buildinfo.WriteVersion(stdout, binary); err != nil {
			_, _ = fmt.Fprintln(stderr, err.Error())
			return 1
		}
		return 0
	}
	if binary == "anylink" && len(args) >= 1 && args[0] == "control" {
		return control.RunCLI(args[1:], stdout, stderr)
	}
	if binary == "anylink-bootstrap" {
		return bootstrapcli.Run(args, os.Stdin, stdout, stderr)
	}
	_, _ = fmt.Fprintln(stderr, NotImplemented)
	return 1
}

// Main wires os.Args into Run for a command binary.
func Main(binary string) {
	os.Exit(Run(binary, os.Args[1:], os.Stdout, os.Stderr))
}
