package cli_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/FengYuchen1314/anylink/internal/apperror"
	"github.com/FengYuchen1314/anylink/internal/buildinfo/cli"
)

func TestVersionExitZero(t *testing.T) {
	var out, errb bytes.Buffer
	if code := cli.Run("wiremesh-agent", []string{"--version"}, &out, &errb); code != 0 {
		t.Fatalf("code=%d err=%s", code, errb.String())
	}
	if !strings.Contains(out.String(), "wiremesh-agent") {
		t.Fatal(out.String())
	}
}

func TestUnknownSubcommandNotImplemented(t *testing.T) {
	var out, errb bytes.Buffer
	code := cli.Run("wiremesh-control", []string{"serve"}, &out, &errb)
	if code != 1 || !strings.Contains(errb.String(), apperror.NotImplemented) {
		t.Fatalf("code=%d stderr=%q", code, errb.String())
	}
}
