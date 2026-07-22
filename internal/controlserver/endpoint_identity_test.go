package controlserver

import (
	"encoding/json"
	"testing"

	"github.com/FengYuchen1314/anylink/internal/domain"
)

func TestPrimaryEndpointKeepsLocalListenAddress(t *testing.T) {
	raw := []byte(`{"listen_host":"127.0.0.1","listen_port":8443,"public_url":"https://old.example:8443"}`)
	ep := &domain.ControllerEndpoint{Scheme: "https", Host: "control.example", Port: 443}
	updated, err := identityWithPrimaryEndpoint(raw, ep)
	if err != nil {
		t.Fatal(err)
	}
	var identity map[string]any
	if err := json.Unmarshal(updated, &identity); err != nil {
		t.Fatal(err)
	}
	if got := identity["listen_host"]; got != "127.0.0.1" {
		t.Fatalf("listen_host changed to %v", got)
	}
	if got := identity["public_url"]; got != "https://control.example:443" {
		t.Fatalf("public_url=%v", got)
	}
}
