package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/FengYuchen1314/anylink/internal/buildinfo"
	"github.com/FengYuchen1314/anylink/internal/domain"
)

const DefaultHeartbeatInterval = 30 * time.Second

// HeartbeatRequest is sent by the agent each tick.
type HeartbeatRequest struct {
	AppliedConfigVersion int64                        `json:"applied_config_version"`
	AgentVersion         string                       `json:"agent_version"`
	Health               string                       `json:"health"`
	TransactionPhase     domain.AgentTransactionPhase `json:"transaction_phase,omitempty"`
	TransactionVersion   int64                        `json:"transaction_version,omitempty"`
	OperationID          domain.OperationID           `json:"operation_id,omitempty"`
	LinkHandshakes       []LinkHandshakeReport        `json:"link_handshakes,omitempty"`
}

// HeartbeatResponse is returned by the controller.
type HeartbeatResponse struct {
	NodeState            string                `json:"node_state"`
	DesiredConfigVersion int64                 `json:"desired_config_version"`
	DesiredConfig        json.RawMessage       `json:"desired_config,omitempty"`
	ConfigCommand        *domain.ConfigCommand `json:"config_command,omitempty"`
}

// Client talks to controller agent APIs over mTLS with endpoint fallback (T13).
type Client struct {
	HTTP      *http.Client
	Endpoints []string
	mu        sync.Mutex
	baseIndex int
}

// NewClient builds an mTLS HTTP client with ordered controller endpoints.
func NewClient(mat *Material) (*Client, error) {
	if len(mat.Identity.ControllerEndpoints) == 0 {
		return nil, fmt.Errorf("agent: no controller endpoints")
	}
	cfg, err := mat.ClientTLSConfig()
	if err != nil {
		return nil, err
	}
	eps, err := normalizeControllerEndpoints(mat.Identity.ControllerEndpoints)
	if err != nil {
		return nil, err
	}
	return &Client{
		Endpoints: eps,
		HTTP: &http.Client{
			Timeout:   30 * time.Second,
			Transport: &http.Transport{TLSClientConfig: cfg},
		},
	}, nil
}

// Heartbeat posts agent liveness and returns desired config metadata.
func (c *Client) Heartbeat(req HeartbeatRequest) (*HeartbeatResponse, error) {
	if req.AgentVersion == "" {
		req.AgentVersion = buildinfo.Version
	}
	if req.Health == "" {
		req.Health = "ok"
	}
	if req.TransactionPhase == "" {
		req.TransactionPhase = domain.AgentTxNone
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("agent: heartbeat marshal: %w", err)
	}
	var lastErr error
	c.mu.Lock()
	endpoints := append([]string(nil), c.Endpoints...)
	start := c.baseIndex
	c.mu.Unlock()
	n := len(endpoints)
	for i := 0; i < n; i++ {
		idx := (start + i) % n
		base := endpoints[idx]
		httpReq, err := http.NewRequest(http.MethodPost, base+"/api/v1/agent/heartbeat", bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		resp, err := c.HTTP.Do(httpReq)
		if err != nil {
			lastErr = err
			continue
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("agent: heartbeat http %d: %s", resp.StatusCode, string(raw))
			continue
		}
		c.mu.Lock()
		c.baseIndex = 0
		for currentIndex, current := range c.Endpoints {
			if current == base {
				c.baseIndex = currentIndex
				break
			}
		}
		c.mu.Unlock()
		var out HeartbeatResponse
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, err
		}
		return &out, nil
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("agent: no controller endpoints")
}

// ReloadEndpoints updates fallback list after desired config apply.
func (c *Client) ReloadEndpoints(urls []string) {
	eps, err := normalizeControllerEndpoints(urls)
	if err != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Endpoints = eps
	if c.baseIndex >= len(eps) {
		c.baseIndex = 0
	}
}

func normalizeControllerEndpoints(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("agent: no controller endpoints")
	}
	seen := map[string]struct{}{}
	var out []string
	for _, endpoint := range raw {
		u, err := url.Parse(strings.TrimSpace(endpoint))
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
			return nil, fmt.Errorf("agent: invalid controller HTTPS endpoint %q", endpoint)
		}
		port := 443
		if u.Port() != "" {
			port, err = strconv.Atoi(u.Port())
		}
		if err != nil || port < 1 || port > 65535 || domain.ValidateEndpoint(domain.Endpoint{Host: u.Hostname(), Port: uint16(port)}) != nil {
			return nil, fmt.Errorf("agent: invalid controller HTTPS endpoint %q", endpoint)
		}
		canonical := strings.TrimRight(u.String(), "/")
		if _, ok := seen[canonical]; ok {
			continue
		}
		seen[canonical] = struct{}{}
		out = append(out, canonical)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("agent: no controller endpoints")
	}
	return out, nil
}
