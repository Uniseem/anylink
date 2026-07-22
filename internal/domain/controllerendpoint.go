package domain

import (
	"fmt"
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
	ID          ControllerEndpointID
	Scheme      string // https
	Host        string
	Port        uint16
	Priority    int
	State       ControllerEndpointState
	CreatedAt   time.Time
	ValidatedAt *time.Time
}

func (e ControllerEndpoint) BaseURL() string {
	if e.Scheme == "" {
		return fmt.Sprintf("https://%s:%d", e.Host, e.Port)
	}
	return fmt.Sprintf("%s://%s:%d", e.Scheme, e.Host, e.Port)
}
