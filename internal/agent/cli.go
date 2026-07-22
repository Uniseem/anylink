package agent

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/FengYuchen1314/anylink/internal/apperror"
)

// RunCLI handles wiremesh-agent subcommands.
func RunCLI(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: wiremesh-agent run")
		return 1
	}
	switch args[0] {
	case "run":
		return runAgent(args[1:], stderr)
	default:
		_, _ = fmt.Fprintln(stderr, apperror.NotImplemented)
		return 1
	}
}

func runAgent(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir := fs.String("data-dir", DefaultDataDir, "agent data directory")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := Run(RunConfig{DataDir: *dataDir, BaseContext: ctx}); err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 1
	}
	return 0
}
