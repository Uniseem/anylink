package cli_test

import (
	"bytes"
	"strings"
	"testing"

	"anylink/internal/buildinfo/cli"
)

func TestVersion(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := cli.Run("anylink", []string{"--version"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("exit %d stderr=%q", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "protocol: 1-1") {
		t.Fatalf("unexpected version output:\n%s", out.String())
	}
}

func TestNotImplemented(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := cli.Run("anylink", []string{"control", "init"}, &out, &errBuf)
	if code != 1 {
		t.Fatalf("exit %d", code)
	}
	if strings.TrimSpace(errBuf.String()) != cli.NotImplemented {
		t.Fatalf("stderr=%q", errBuf.String())
	}
}

func TestNoArgs(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := cli.Run("anylink", nil, &out, &errBuf)
	if code != 1 || strings.TrimSpace(errBuf.String()) != cli.NotImplemented {
		t.Fatalf("code=%d stderr=%q", code, errBuf.String())
	}
}
