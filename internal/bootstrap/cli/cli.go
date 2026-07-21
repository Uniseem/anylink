package bootstrapcli

import (
	"flag"
	"fmt"
	"io"
	"os"

	"anylink/internal/bootstrap/installer"
)

// Run dispatches anylink-bootstrap subcommands.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: anylink-bootstrap install --data-dir DIR")
		return 2
	}
	switch args[0] {
	case "install":
		return runInstall(args[1:], stdin, stdout, stderr)
	default:
		_, _ = fmt.Fprintln(stderr, "not_implemented")
		return 1
	}
}

func runInstall(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir := fs.String("data-dir", "", "bootstrap state directory")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *dataDir == "" {
		_, _ = fmt.Fprintln(stderr, "--data-dir required")
		return 2
	}
	if stdin == nil {
		stdin = os.Stdin
	}
	if err := installer.Install(installer.Config{DataDir: *dataDir, Stdin: stdin, Stdout: stdout}); err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 1
	}
	return 0
}
