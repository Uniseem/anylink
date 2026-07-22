package wgmanager

import (
	"encoding/hex"
	"fmt"
	"net"
	"strings"
	"time"

	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

// PeerMetrics holds runtime stats for one peer.
type PeerMetrics struct {
	PublicKey     string
	Endpoint      string
	AllowedIPs    []string
	TxBytes       int64
	RxBytes       int64
	LastHandshake *time.Time
	PersistentKA  int
}

// DeviceState is the applied WireGuard device view.
type DeviceState struct {
	InterfaceName string
	ListenPort    uint16
	Peers         []PeerMetrics
}

// DeviceConfig is backend-neutral WireGuard intent.
type DeviceConfig struct {
	InterfaceName string
	PrivateKey    wgtypes.Key
	ListenPort    int
	FirewallMark  int
	Peers         []PeerConfig
}

// PeerConfig is one peer to configure.
type PeerConfig struct {
	PublicKey           wgtypes.Key
	Endpoint            *net.UDPAddr
	PersistentKeepalive time.Duration
	AllowedIPs          []net.IPNet
	ReplaceAllowedIPs   bool
}

// ParsePrivateKeyHex loads a WireGuard private key from hex or base64.
func ParsePrivateKeyHex(raw string) (wgtypes.Key, error) {
	raw = strings.TrimSpace(raw)
	if k, err := wgtypes.ParseKey(raw); err == nil {
		return k, nil
	}
	b, err := hex.DecodeString(raw)
	if err != nil || len(b) != wgtypes.KeyLen {
		return wgtypes.Key{}, fmt.Errorf("wgmanager: bad private key")
	}
	var k wgtypes.Key
	copy(k[:], b)
	return k, nil
}

// ParsePublicKey accepts WireGuard base64 or 32-byte hex public keys.
func ParsePublicKey(s string) (wgtypes.Key, error) {
	s = strings.TrimSpace(s)
	if k, err := wgtypes.ParseKey(s); err == nil {
		return k, nil
	}
	raw, err := hex.DecodeString(s)
	if err != nil || len(raw) != wgtypes.KeyLen {
		return wgtypes.Key{}, fmt.Errorf("wgmanager: bad public key")
	}
	var k wgtypes.Key
	copy(k[:], raw)
	return k, nil
}

// ParseEndpoint parses host:port UDP endpoints.
func ParseEndpoint(hostport string) (*net.UDPAddr, error) {
	hostport = strings.TrimSpace(hostport)
	if hostport == "" {
		return nil, nil
	}
	return net.ResolveUDPAddr("udp", hostport)
}

// ParseAllowedIP parses CIDR strings into IPNet values.
func ParseAllowedIP(cidr string) (net.IPNet, error) {
	_, n, err := net.ParseCIDR(strings.TrimSpace(cidr))
	if err != nil {
		return net.IPNet{}, err
	}
	return *n, nil
}
