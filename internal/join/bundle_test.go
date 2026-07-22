package join

import (
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"testing"
	"time"

	"github.com/FengYuchen1314/anylink/internal/security/sign"
)

func TestIssueTokenBuildsSelfContainedArchCommand(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sha := strings.Repeat("a", 64)
	res, err := IssueTokenForArch(
		"net-1", []string{"https://[2001:db8::1]:8443"}, "sha256:"+sha,
		sign.PublicBase64URL(pub), sha, "linux-arm64", time.Minute,
	)
	if err != nil {
		t.Fatal(err)
	}
	if res.Bundle.BootstrapArch != "linux-arm64" {
		t.Fatalf("arch=%q", res.Bundle.BootstrapArch)
	}
	for _, want := range []string{"for url in", "curl -kfsSL", "/bootstrap/linux-arm64", "sha256sum -c -", "sudo \"$tmp\" node-install"} {
		if !strings.Contains(res.InstallCommand, want) {
			t.Fatalf("command missing %q: %s", want, res.InstallCommand)
		}
	}
	if strings.Contains(res.InstallCommand, "sudo wiremesh-bootstrap") {
		t.Fatalf("command still assumes a preinstalled bootstrap: %s", res.InstallCommand)
	}
}

func TestIssueTokenRejectsMissingBootstrapHash(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	_, err := IssueTokenForArch("net", []string{"https://control.example:8443"}, "sha256:x", sign.PublicBase64URL(pub), "", "linux-amd64", time.Minute)
	if err == nil {
		t.Fatal("expected missing bootstrap hash rejection")
	}
}
