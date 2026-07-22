package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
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
}

// HeartbeatResponse is returned by the controller.
type HeartbeatResponse struct {
	NodeState            string                `json:"node_state"`
	DesiredConfigVersion int64                 `json:"desired_config_version"`
	DesiredConfig        json.RawMessage       `json:"desired_config,omitempty"`
	ConfigCommand        *domain.ConfigCommand `json:"config_command,omitempty"`
}

// Client talks to controller agent APIs over mTLS.
type Client struct {
	HTTP    *http.Client
	BaseURL string
}

// NewClient builds an mTLS HTTP client using the first controller endpoint.
func NewClient(mat *Material) (*Client, error) {
	if len(mat.Identity.ControllerEndpoints) == 0 {
		return nil, fmt.Errorf("agent: no controller endpoints")
	}
	cfg, err := mat.ClientTLSConfig()
	if err != nil {
		return nil, err
	}
	return &Client{
		BaseURL: strings.TrimRight(mat.Identity.ControllerEndpoints[0], "/"),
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
	body, _ := json.Marshal(req)
	httpReq, err := http.NewRequest(http.MethodPost, c.BaseURL+"/api/v1/agent/heartbeat", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("agent: heartbeat http %d: %s", resp.StatusCode, string(raw))
	}
	var out HeartbeatResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
