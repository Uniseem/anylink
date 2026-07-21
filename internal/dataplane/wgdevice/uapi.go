// Package wgdevice wraps a single wireguard-go Device with Peer UAPI apply/verify (§31.5).
package wgdevice

import (
	"encoding/hex"
	"fmt"
	"strings"
)

// PeerSpec is the business-layer expectation for one WireGuard peer (§31.5).
type PeerSpec struct {
	PublicKey               string // hex
	AllowedIP               string // transport /32, e.g. "198.19.0.2/32"
	Endpoint                string // host:port; empty for listener
	PersistentKeepaliveSecs uint16 // 25 initiator; 0 listener
}

// DeviceSpec is the local device UAPI prefix.
type DeviceSpec struct {
	PrivateKey string // hex
	ListenPort uint16
	Peers      []PeerSpec
}

// BuildUAPI produces wireguard-go IPC set configuration text.
func BuildUAPI(d DeviceSpec) string {
	var b strings.Builder
	fmt.Fprintf(&b, "private_key=%s\n", normalizeHex(d.PrivateKey))
	fmt.Fprintf(&b, "listen_port=%d\n", d.ListenPort)
	fmt.Fprintf(&b, "replace_peers=true\n")
	for _, p := range d.Peers {
		fmt.Fprintf(&b, "public_key=%s\n", normalizeHex(p.PublicKey))
		fmt.Fprintf(&b, "replace_allowed_ips=true\n")
		fmt.Fprintf(&b, "allowed_ip=%s\n", p.AllowedIP)
		if p.Endpoint != "" {
			fmt.Fprintf(&b, "endpoint=%s\n", p.Endpoint)
		}
		fmt.Fprintf(&b, "persistent_keepalive_interval=%d\n", p.PersistentKeepaliveSecs)
	}
	return b.String()
}

// BuildUpsertPeerUAPI adds or updates one peer without replace_peers.
func BuildUpsertPeerUAPI(p PeerSpec) string {
	var b strings.Builder
	fmt.Fprintf(&b, "public_key=%s\n", normalizeHex(p.PublicKey))
	fmt.Fprintf(&b, "replace_allowed_ips=true\n")
	fmt.Fprintf(&b, "allowed_ip=%s\n", p.AllowedIP)
	if p.Endpoint != "" {
		fmt.Fprintf(&b, "endpoint=%s\n", p.Endpoint)
	}
	fmt.Fprintf(&b, "persistent_keepalive_interval=%d\n", p.PersistentKeepaliveSecs)
	return b.String()
}

// BuildRemovePeerUAPI removes a peer by public key.
func BuildRemovePeerUAPI(pubHex string) string {
	return fmt.Sprintf("public_key=%s\nremove=true\n", normalizeHex(pubHex))
}

func normalizeHex(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	s = strings.TrimPrefix(s, "0x")
	if _, err := hex.DecodeString(s); err != nil {
		return s
	}
	return s
}

// PeerView is a parsed IpcGet peer section (order-independent).
type PeerView struct {
	PublicKey               string
	AllowedIPs              []string
	Endpoint                string
	PersistentKeepaliveSecs uint16
}

// DeviceView is a parsed IpcGet device.
type DeviceView struct {
	PrivateKey string
	ListenPort uint16
	Peers      []PeerView
}

// ParseUAPIGet parses IpcGet output without relying on field order within a peer.
func ParseUAPIGet(s string) DeviceView {
	var d DeviceView
	var cur *PeerView
	flush := func() {
		if cur != nil {
			d.Peers = append(d.Peers, *cur)
			cur = nil
		}
	}
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch k {
		case "private_key":
			flush()
			d.PrivateKey = v
		case "listen_port":
			flush()
			var p uint16
			_, _ = fmt.Sscanf(v, "%d", &p)
			d.ListenPort = p
		case "public_key":
			flush()
			cur = &PeerView{PublicKey: v}
		case "allowed_ip":
			if cur != nil {
				cur.AllowedIPs = append(cur.AllowedIPs, v)
			}
		case "endpoint":
			if cur != nil {
				cur.Endpoint = v
			}
		case "persistent_keepalive_interval":
			if cur != nil {
				var p uint16
				_, _ = fmt.Sscanf(v, "%d", &p)
				cur.PersistentKeepaliveSecs = p
			}
		}
	}
	flush()
	return d
}

// VerifyPeers checks that every PeerSpec appears in the IpcGet view (§31.5).
func VerifyPeers(want DeviceSpec, got DeviceView) error {
	if got.ListenPort != want.ListenPort {
		return fmt.Errorf("listen_port: got %d want %d", got.ListenPort, want.ListenPort)
	}
	byPub := map[string]PeerView{}
	for _, p := range got.Peers {
		byPub[strings.ToLower(p.PublicKey)] = p
	}
	for _, w := range want.Peers {
		g, ok := byPub[normalizeHex(w.PublicKey)]
		if !ok {
			return fmt.Errorf("missing peer %s", w.PublicKey)
		}
		found := false
		for _, a := range g.AllowedIPs {
			if a == w.AllowedIP {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("peer %s allowed_ip missing %s in %v", w.PublicKey, w.AllowedIP, g.AllowedIPs)
		}
		// Empty want.Endpoint means listener role: learned roaming endpoint is OK.
		if w.Endpoint != "" && g.Endpoint != "" && !strings.EqualFold(g.Endpoint, w.Endpoint) {
			// Endpoint may be normalized; soft check contains host.
			if !strings.Contains(strings.ToLower(g.Endpoint), strings.ToLower(strings.Split(w.Endpoint, ":")[0])) {
				return fmt.Errorf("peer %s endpoint got %q want %q", w.PublicKey, g.Endpoint, w.Endpoint)
			}
		}
		if g.PersistentKeepaliveSecs != w.PersistentKeepaliveSecs {
			return fmt.Errorf("peer %s keepalive got %d want %d", w.PublicKey, g.PersistentKeepaliveSecs, w.PersistentKeepaliveSecs)
		}
	}
	return nil
}
