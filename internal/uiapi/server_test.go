package uiapi_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/google/uuid"

	"anylink/internal/controller/operations"
	"anylink/internal/uiapi"
)

func newTestServer(t *testing.T) *uiapi.Server {
	t.Helper()
	ops := operations.NewStore()
	svc := uiapi.NewMemoryService(ops)
	s, err := uiapi.NewServer("test-password", svc, 21)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func login(t *testing.T, h http.Handler) (cookie, csrf string) {
	t.Helper()
	body := `{"username":"admin","password":"test-password"}`
	req := httptest.NewRequest(http.MethodPost, "/ui/api/login", strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != 200 {
		t.Fatalf("login %d %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		CSRF string `json:"csrf_token"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	for _, c := range rr.Result().Cookies() {
		if c.Name == "anylink_session" {
			cookie = c.Value
		}
	}
	if cookie == "" || resp.CSRF == "" {
		t.Fatal("missing session/csrf")
	}
	return cookie, resp.CSRF
}

func TestAllowlistRejectsNonLocal(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()
	req := httptest.NewRequest(http.MethodPost, "/ui/api/login", strings.NewReader(`{}`))
	req.RemoteAddr = "8.8.8.8:99"
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("%d", rr.Code)
	}
}

func TestProxySpoofingIgnoredWithoutTrustedProxy(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()
	// Attacker on internet spoofs XFF as loopback — must still be forbidden.
	req := httptest.NewRequest(http.MethodPost, "/ui/api/login", strings.NewReader(`{}`))
	req.RemoteAddr = "203.0.113.9:99"
	req.Header.Set("X-Forwarded-For", "127.0.0.1")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("spoof must fail: %d", rr.Code)
	}
}

func TestTrustedProxyUsesForwardedClient(t *testing.T) {
	s := newTestServer(t)
	s.Access.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	s.Access.AllowCIDRs = []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}
	h := s.Handler()
	body := `{"username":"admin","password":"test-password"}`
	req := httptest.NewRequest(http.MethodPost, "/ui/api/login", strings.NewReader(body))
	req.RemoteAddr = "10.1.2.3:443"
	req.Header.Set("X-Forwarded-For", "192.0.2.55")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != 200 {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
}

func TestUnauthorizedWithoutSession(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()
	req := httptest.NewRequest(http.MethodGet, "/ui/api/topology", nil)
	req.RemoteAddr = "127.0.0.1:1"
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != 401 {
		t.Fatalf("%d", rr.Code)
	}
}

func TestRevisionConflict(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()
	cookie, csrf := login(t, h)
	body := `{"base_snapshot_revision":99,"name":"x"}`
	req := httptest.NewRequest(http.MethodPatch, "/ui/api/nodes/1", strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:1"
	req.AddCookie(&http.Cookie{Name: "anylink_session", Value: cookie})
	req.Header.Set("X-CSRF-Token", csrf)
	req.Header.Set("Idempotency-Key", uuid.NewString())
	req.Header.Set("If-Match", "snapshot-99")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != 409 {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
	var err uiapi.APIError
	_ = json.Unmarshal(rr.Body.Bytes(), &err)
	if err.Error != "revision_conflict" {
		t.Fatal(err)
	}
}

func TestIdempotencyPayloadMismatch(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()
	cookie, csrf := login(t, h)
	key := uuid.NewString()
	mk := func(name string) *http.Request {
		body := `{"base_snapshot_revision":21,"name":"` + name + `"}`
		req := httptest.NewRequest(http.MethodPatch, "/ui/api/nodes/1", strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:1"
		req.AddCookie(&http.Cookie{Name: "anylink_session", Value: cookie})
		req.Header.Set("X-CSRF-Token", csrf)
		req.Header.Set("Idempotency-Key", key)
		req.Header.Set("If-Match", "snapshot-21")
		return req
	}
	rr1 := httptest.NewRecorder()
	h.ServeHTTP(rr1, mk("a"))
	if rr1.Code != 202 {
		t.Fatalf("first %d %s", rr1.Code, rr1.Body.String())
	}
	rr2 := httptest.NewRecorder()
	h.ServeHTTP(rr2, mk("b"))
	if rr2.Code != 409 {
		t.Fatalf("mismatch %d", rr2.Code)
	}
	var err uiapi.APIError
	_ = json.Unmarshal(rr2.Body.Bytes(), &err)
	if err.Error != "idempotency_payload_mismatch" {
		t.Fatal(err)
	}
}

func TestIdempotentReplaySameBody(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()
	cookie, csrf := login(t, h)
	key := uuid.NewString()
	body := `{"base_snapshot_revision":21,"name":"same"}`
	do := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPatch, "/ui/api/nodes/1", strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:1"
		req.AddCookie(&http.Cookie{Name: "anylink_session", Value: cookie})
		req.Header.Set("X-CSRF-Token", csrf)
		req.Header.Set("Idempotency-Key", key)
		req.Header.Set("If-Match", "snapshot-21")
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr
	}
	a := do()
	b := do()
	if a.Code != 202 || b.Code != 202 {
		t.Fatalf("%d %d", a.Code, b.Code)
	}
	var oa, ob uiapi.Operation
	_ = json.Unmarshal(a.Body.Bytes(), &oa)
	_ = json.Unmarshal(b.Body.Bytes(), &ob)
	if oa.ID == "" || oa.ID != ob.ID {
		t.Fatalf("%+v %+v", oa, ob)
	}
}

func TestOperationGet(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()
	cookie, csrf := login(t, h)
	body := `{"base_snapshot_revision":21,"name":"n"}`
	req := httptest.NewRequest(http.MethodPatch, "/ui/api/nodes/1", strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:1"
	req.AddCookie(&http.Cookie{Name: "anylink_session", Value: cookie})
	req.Header.Set("X-CSRF-Token", csrf)
	req.Header.Set("Idempotency-Key", uuid.NewString())
	req.Header.Set("If-Match", "snapshot-21")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	var op uiapi.Operation
	_ = json.Unmarshal(rr.Body.Bytes(), &op)
	req2 := httptest.NewRequest(http.MethodGet, "/ui/api/operations/"+op.ID, nil)
	req2.RemoteAddr = "127.0.0.1:1"
	req2.AddCookie(&http.Cookie{Name: "anylink_session", Value: cookie})
	rr2 := httptest.NewRecorder()
	h.ServeHTTP(rr2, req2)
	if rr2.Code != 200 {
		t.Fatal(rr2.Body.String())
	}
}

func TestSecretRedaction(t *testing.T) {
	msg := uiapi.RedactSecrets("ticket: SUPERSECRET install_command=curl ... private_key=abcdef0123456789abcdef0123456789")
	if strings.Contains(msg, "SUPERSECRET") || strings.Contains(msg, "abcdef0123456789") {
		t.Fatal(msg)
	}
	details := uiapi.RedactJSONMap(map[string]any{
		"ticket":          "raw-ticket",
		"session_token":   "sess",
		"ok":              "visible",
		"private_key_pem": "-----BEGIN PRIVATE KEY-----\nabc\n-----END PRIVATE KEY-----",
	})
	if details["ticket"] != "[REDACTED]" || details["ok"] != "visible" {
		t.Fatalf("%v", details)
	}
	b := uiapi.MustRedactedJSON(map[string]string{"ticket": "leak"})
	if bytes.Contains(b, []byte("leak")) {
		t.Fatal(string(b))
	}
}

func TestSessionStoresHashNotRaw(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()
	cookie, _ := login(t, h)
	hexHash := s.Sessions.DebugSessionHashHex(cookie)
	if hexHash == "" || hexHash == cookie {
		t.Fatal("expected hash distinct from raw cookie")
	}
}

func TestCreateLinkDelegatesToOperations(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()
	cookie, csrf := login(t, h)
	body := `{
		"base_snapshot_revision":21,
		"listener_node_id":1,
		"initiator_node_id":2,
		"listener_endpoint_host":"203.0.113.1",
		"listener_wg_endpoint_port":51820
	}`
	req := httptest.NewRequest(http.MethodPost, "/ui/api/links", strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:1"
	req.AddCookie(&http.Cookie{Name: "anylink_session", Value: cookie})
	req.Header.Set("X-CSRF-Token", csrf)
	req.Header.Set("Idempotency-Key", uuid.NewString())
	req.Header.Set("If-Match", "snapshot-21")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != 202 {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
	reqG := httptest.NewRequest(http.MethodGet, "/ui/api/links/1", nil)
	reqG.RemoteAddr = "127.0.0.1:1"
	reqG.AddCookie(&http.Cookie{Name: "anylink_session", Value: cookie})
	rrG := httptest.NewRecorder()
	h.ServeHTTP(rrG, reqG)
	if rrG.Code != 200 {
		t.Fatal(rrG.Body.String())
	}
	b, _ := io.ReadAll(rrG.Body)
	if !bytes.Contains(b, []byte("BusinessRefCount")) {
		t.Fatal(string(b))
	}
}

func TestPathPreviewDelegatesEngine(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()
	cookie, _ := login(t, h)
	req := httptest.NewRequest(http.MethodPost, "/ui/api/path-preview", strings.NewReader(`{"src_node_id":1,"dst_node_id":2}`))
	req.RemoteAddr = "127.0.0.1:1"
	req.AddCookie(&http.Cookie{Name: "anylink_session", Value: cookie})
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != 200 || !bytes.Contains(rr.Body.Bytes(), []byte("controller_resolver")) {
		t.Fatal(rr.Body.String())
	}
}

func TestIfMatchMustMatchBodyRevision(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()
	cookie, csrf := login(t, h)
	body := `{"base_snapshot_revision":21,"name":"x"}`
	req := httptest.NewRequest(http.MethodPatch, "/ui/api/nodes/1", strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:1"
	req.AddCookie(&http.Cookie{Name: "anylink_session", Value: cookie})
	req.Header.Set("X-CSRF-Token", csrf)
	req.Header.Set("Idempotency-Key", uuid.NewString())
	req.Header.Set("If-Match", "snapshot-20")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != 409 {
		t.Fatalf("%d", rr.Code)
	}
}
