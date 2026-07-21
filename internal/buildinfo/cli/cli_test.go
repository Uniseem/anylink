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

func TestControlInitDispatched(t *testing.T) {
	var out, errBuf bytes.Buffer
	// Missing required flags → control package error, not stub not_implemented.
	code := cli.Run("anylink", []string{"control", "init"}, &out, &errBuf)
	if code == 0 {
		t.Fatal("expected failure")
	}
	if strings.Contains(errBuf.String(), cli.NotImplemented) {
		t.Fatalf("should dispatch to control: %q", errBuf.String())
	}
}

func TestOtherStillNotImplemented(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := cli.Run("anylink", []string{"agent", "run"}, &out, &errBuf)
	if code != 1 || strings.TrimSpace(errBuf.String()) != cli.NotImplemented {
		t.Fatalf("code=%d stderr=%q", code, errBuf.String())
	}
}

func TestNoArgs(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := cli.Run("anylink", nil, &out, &errBuf)
	if code != 1 || strings.TrimSpace(errBuf.String()) != cli.NotImplemented {
		t.Fatalf("code=%d stderr=%q", code, errBuf.String())
	}
}
