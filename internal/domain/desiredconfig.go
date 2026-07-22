package domain

import (
	"encoding/json"
	"fmt"
)

// DesiredConfig is the controller-compiled node config (§14).
type DesiredConfig struct {
	SchemaVersion int              `json:"schema_version"`
	NodeID        string           `json:"node_id"`
	ConfigVersion int64            `json:"config_version"`
	WireGuard     WireGuardConfig  `json:"wireguard"`
	Routes        []RouteConfig    `json:"routes"`
	Firewall      FirewallConfig   `json:"firewall"`
	Controller    ControllerConfig `json:"controller"`
	ConfigHash    string           `json:"config_hash"`
}

// WireGuardConfig is the WireGuard slice of DesiredConfig.
type WireGuardConfig struct {
	InterfaceName string          `json:"interface_name"`
	ListenPort    uint16          `json:"listen_port"`
	MTU           int             `json:"mtu"`
	Addresses     []string        `json:"addresses"`
	Peers         []WireGuardPeer `json:"peers"`
}

// WireGuardPeer is one WireGuard peer entry.
type WireGuardPeer struct {
	NodeID              string   `json:"node_id"`
	PublicKey           string   `json:"public_key"`
	Endpoint            string   `json:"endpoint,omitempty"`
	PersistentKeepalive int      `json:"persistent_keepalive,omitempty"`
	AllowedIPs          []string `json:"allowed_ips"`
}

// RouteConfig is a kernel route (applied in T06).
type RouteConfig struct {
	Destination     string `json:"destination"`
	Device          string `json:"device"`
	PreferredSource string `json:"preferred_source"`
}

// FirewallConfig is nftables intent (applied in T07).
type FirewallConfig struct {
	MemberSets   map[string][]string `json:"member_sets"`
	ForwardRules []json.RawMessage   `json:"forward_rules"`
}

// ControllerConfig lists controller endpoints for agents.
type ControllerConfig struct {
	Endpoints []ControllerEndpointRef `json:"endpoints"`
}

// ControllerEndpointRef is a lightweight endpoint reference in desired config.
type ControllerEndpointRef struct {
	URL      string `json:"url"`
	Priority int    `json:"priority"`
	State    string `json:"state"`
}

// ParseDesiredConfig unmarshals and validates baseline §14 JSON.
func ParseDesiredConfig(raw []byte) (*DesiredConfig, error) {
	var cfg DesiredConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, err
	}
	if cfg.SchemaVersion != 1 || cfg.NodeID == "" {
		return nil, fmt.Errorf("domain: invalid desired config")
	}
	if cfg.WireGuard.InterfaceName == "" {
		cfg.WireGuard.InterfaceName = "wgmesh0"
	}
	if cfg.WireGuard.ListenPort == 0 {
		cfg.WireGuard.ListenPort = 51820
	}
	return &cfg, nil
}

// BaselineDesiredConfig builds version-1 unlinked config for a node (no peers).
func BaselineDesiredConfig(nodeID, transportIP string, listenPort uint16) *DesiredConfig {
	if listenPort == 0 {
		listenPort = 51820
	}
	return &DesiredConfig{
		SchemaVersion: 1,
		NodeID:        nodeID,
		ConfigVersion: 1,
		WireGuard: WireGuardConfig{
			InterfaceName: "wgmesh0",
			ListenPort:    listenPort,
			MTU:           1380,
			Addresses:     []string{transportIP},
			Peers:         nil,
		},
		Routes:     nil,
		Firewall:   FirewallConfig{MemberSets: map[string][]string{}, ForwardRules: nil},
		Controller: ControllerConfig{Endpoints: nil},
		ConfigHash: "sha256:baseline",
	}
}
