package agent

import "testing"

func TestNormalizeControllerEndpointsRejectsHTTPAndDeduplicates(t *testing.T) {
	if _, err := normalizeControllerEndpoints([]string{"http://control.example:8080"}); err == nil {
		t.Fatal("accepted insecure controller endpoint")
	}
	got, err := normalizeControllerEndpoints([]string{"https://control.example:8443/", "https://control.example:8443"})
	if err != nil || len(got) != 1 || got[0] != "https://control.example:8443" {
		t.Fatalf("got=%v err=%v", got, err)
	}
}
