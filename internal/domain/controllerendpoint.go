package domain

import (
	"fmt"
	"net"
	"strings"
	"time"
)

// ControllerEndpointState follows baseline §17.
type ControllerEndpointState string

const (
	EndpointCandidate      ControllerEndpointState = "candidate"
	EndpointActivePrimary  ControllerEndpointState = "active_primary"
	EndpointActiveFallback ControllerEndpointState = "active_fallback"
	EndpointRetiring       ControllerEndpointState = "retiring"
	EndpointRetired        ControllerEndpointState = "retired"
	EndpointFailed         ControllerEndpointState = "failed"
)

var allEndpointStates = []ControllerEndpointState{
	EndpointCandidate, EndpointActivePrimary, EndpointActiveFallback,
	EndpointRetiring, EndpointRetired, EndpointFailed,
}

func ParseControllerEndpointState(s string) (ControllerEndpointState, error) {
	st := ControllerEndpointState(s)
	for _, v := range allEndpointStates {
		if st == v {
			return st, nil
		}
	}
	return "", fmt.Errorf("domain: unknown controller endpoint state %q", s)
}

func (s ControllerEndpointState) Valid() bool {
	_, err := ParseControllerEndpointState(string(s))
	return err == nil
}

func (s ControllerEndpointState) IsUsableByAgent() bool {
	switch s {
	case EndpointActivePrimary, EndpointActiveFallback:
		return true
	default:
		return false
	}
}

// ControllerEndpoint is an HTTPS access address for agents (§17 / §19).
type ControllerEndpoint struct {
	ID          ControllerEndpointID    `json:"id"`
	Scheme      string                  `json:"scheme"` // https
	Host        string                  `json:"host"`
	Port        uint16                  `json:"port"`
	Priority    int                     `json:"priority"`
	State       ControllerEndpointState `json:"state"`
	CreatedAt   time.Time               `json:"created_at"`
	ValidatedAt *time.Time              `json:"validated_at,omitempty"`
}

func (e ControllerEndpoint) BaseURL() string {
	scheme := strings.ToLower(strings.TrimSpace(e.Scheme))
	if scheme == "" {
		scheme = "https"
	}
	host := strings.TrimSpace(e.Host)
	return fmt.Sprintf("%s://%s", scheme, net.JoinHostPort(host, fmt.Sprintf("%d", e.Port)))
}
