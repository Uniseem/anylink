// Package cli provides shared stub main helpers for Anylink command shells (T00).
package cli

import (
	"fmt"
	"io"
	"os"

	"anylink/internal/buildinfo"
)

const NotImplemented = "not_implemented"

// Run is the T00 stub entrypoint: --version prints buildinfo; anything else is not_implemented.
func Run(binary string, args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "--version" || args[0] == "-version" || args[0] == "version") {
		if err := buildinfo.WriteVersion(stdout, binary); err != nil {
			_, _ = fmt.Fprintln(stderr, err.Error())
			return 1
		}
		return 0
	}
	_, _ = fmt.Fprintln(stderr, NotImplemented)
	return 1
}

// Main wires os.Args into Run for a command binary.
func Main(binary string) {
	os.Exit(Run(binary, os.Args[1:], os.Stdout, os.Stderr))
}
