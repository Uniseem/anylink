// Package spec holds repository contract tests against the v1.0 baseline document.
package spec

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const baselineDoc = "WireMesh-树形多跳WireGuard控制器-v1.0-实现基线.md"

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), ".."))
}

func TestBaselineDocumentPresent(t *testing.T) {
	root := repoRoot(t)
	p := filepath.Join(root, baselineDoc)
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, needle := range []string{
		"WireMesh 树形多跳 WireGuard 控制器",
		"v1.0 IMPLEMENTATION BASELINE",
		"## T00：仓库与工具链",
		"ERR_NOT_IMPLEMENTED",
		"initiator -> listener",
	} {
		if !strings.Contains(s, needle) {
			t.Fatalf("baseline missing %q", needle)
		}
	}
}

func TestLegacyArchiveDocumented(t *testing.T) {
	root := repoRoot(t)
	b, err := os.ReadFile(filepath.Join(root, "LEGACY.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "anylink-legacy-end") {
		t.Fatal("LEGACY.md must reference anylink-legacy-end tag")
	}
}

func TestReleaseManifestPlaceholder(t *testing.T) {
	root := repoRoot(t)
	b, err := os.ReadFile(filepath.Join(root, "release", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"product": "wiremesh"`) {
		t.Fatal("manifest product must be wiremesh")
	}
}

func TestLifecycleScriptsContainCompleteSafetyChecks(t *testing.T) {
	root := repoRoot(t)
	install, err := os.ReadFile(filepath.Join(root, "release", "install-control.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"SHA256SUMS", "systemctl enable --now", "WIREMESH_PROXY_LISTEN", "health_check",
		"WireMesh interactive controller setup", "prompt_public_url", "prompt_admin_password",
		"documentation/example public addresses are not allowed", "at least 12 characters",
		"Continue with installation?",
	} {
		if !strings.Contains(string(install), want) {
			t.Fatalf("installer missing %q", want)
		}
	}
	if strings.Contains(string(install), "wiremesh-bootstrap-placeholder") {
		t.Fatal("installer still permits placeholder node assets")
	}
	readme, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(readme), "install-control.sh | sudo bash") {
		t.Fatal("README must lead with the one-command interactive installer")
	}
	uninstall, err := os.ReadFile(filepath.Join(root, "release", "uninstall.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"uninstall_agent", "uninstall_controller", "safe_purge_dir", "ip link delete dev wgmesh0"} {
		if !strings.Contains(string(uninstall), want) {
			t.Fatalf("uninstaller missing %q", want)
		}
	}
	if strings.Contains(string(uninstall), `"$0" controller`) {
		t.Fatal("piped all-mode still recurses through $0")
	}
}
