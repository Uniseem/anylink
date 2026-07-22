package controlserver

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebUIResponsiveLayoutContracts(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	webUIHandler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		`<meta name="viewport" content="width=device-width, initial-scale=1"/>`,
		`.layout > *, .workspace, .control-grid, .output-panel { min-width: 0; }`,
		`white-space: pre-wrap;`,
		`overflow-wrap: anywhere;`,
		`@media (max-width: 760px)`,
		`<h1>WireMesh 控制台</h1>`,
		`id="install-guide"`,
		`function copyInstallCommand()`,
		`typeof value.install_command === 'string'`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("web UI is missing responsive contract %q", want)
		}
	}
	if strings.Contains(body, "innerHTML") {
		t.Error("web UI must not render API data through innerHTML")
	}
}

func TestWebUIResponseSecurityHeaders(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	webUIHandler().ServeHTTP(rec, req)

	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control=%q want no-store", got)
	}
	if got := rec.Header().Get("Content-Security-Policy"); !strings.Contains(got, "frame-ancestors 'none'") {
		t.Errorf("Content-Security-Policy does not prevent framing: %q", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options=%q want nosniff", got)
	}
}
