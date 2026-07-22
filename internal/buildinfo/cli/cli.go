// Package cli is the shared entrypoint for WireMesh command binaries (T00).
package cli

import (
	"fmt"
	"io"
	"os"

	"github.com/FengYuchen1314/anylink/internal/apperror"
	"github.com/FengYuchen1314/anylink/internal/buildinfo"
)

// Run handles --version and returns exit code. Subcommands arrive in T03/T04.
func Run(binary string, args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "--version" || args[0] == "-version" || args[0] == "version") {
		if err := buildinfo.WriteVersion(stdout, binary); err != nil {
			_, _ = fmt.Fprintln(stderr, err.Error())
			return 1
		}
		return 0
	}
	_, _ = fmt.Fprintln(stderr, apperror.NotImplemented)
	return 1
}

// Main wires os.Args into Run.
func Main(binary string) {
	os.Exit(Run(binary, os.Args[1:], os.Stdout, os.Stderr))
}
