package controlserver

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProxyHandlerServesUIHealthButBlocksAgentAndAssets(t *testing.T) {
	srv := New(Config{Identity: Identity{NetworkID: "net-1", PublicURL: "https://control.example:8443"}})
	for _, tc := range []struct {
		path string
		want int
	}{
		{"/healthz", http.StatusOK},
		{"/api/v1/agent/heartbeat", http.StatusNotFound},
		{"/bootstrap/linux-amd64", http.StatusNotFound},
		{"/assets/agent/linux-amd64", http.StatusNotFound},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		rec := httptest.NewRecorder()
		srv.ProxyHandler().ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("%s status=%d want=%d body=%s", tc.path, rec.Code, tc.want, rec.Body.String())
		}
	}
}

func TestProxyListenMustBeLoopback(t *testing.T) {
	if err := validateLoopbackListen("0.0.0.0:8080"); err == nil {
		t.Fatal("accepted public plain HTTP proxy listener")
	}
	for _, addr := range []string{"127.0.0.1:8080", "[::1]:8080", "localhost:8080"} {
		if err := validateLoopbackListen(addr); err != nil {
			t.Fatalf("%s: %v", addr, err)
		}
	}
}
