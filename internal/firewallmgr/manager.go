package firewallmgr

import (
	"fmt"
	"sort"
	"strings"

	"github.com/FengYuchen1314/anylink/internal/domain"
)

// ForwardRule is one nftables forward policy line (T07).
type ForwardRule struct {
	SourceSet      string `json:"source_set"`
	DestinationSet string `json:"destination_set"`
	Action         string `json:"action"`
}

// Intent is backend-neutral firewall state.
type Intent struct {
	InterfaceName string
	MemberSets    map[string][]string
	ForwardRules  []ForwardRule
}

// Backend applies firewall intent atomically.
type Backend interface {
	Apply(intent Intent) error
	State() (*Intent, error)
}

// Manager builds intent from DesiredConfig firewall section.
type Manager struct {
	Backend Backend
}

func (m *Manager) Apply(cfg *domain.DesiredConfig) error {
	if m == nil || m.Backend == nil {
		return fmt.Errorf("firewallmgr: nil backend")
	}
	if cfg == nil {
		return nil
	}
	intent := Intent{
		InterfaceName: cfg.WireGuard.InterfaceName,
		MemberSets:    map[string][]string{},
		ForwardRules:  []ForwardRule{},
	}
	for name, addrs := range cfg.Firewall.MemberSets {
		cp := append([]string(nil), addrs...)
		sort.Strings(cp)
		intent.MemberSets[name] = cp
	}
	for _, raw := range cfg.Firewall.ForwardRules {
		var r ForwardRule
		if err := decodeRule(raw, &r); err != nil {
			return err
		}
		intent.ForwardRules = append(intent.ForwardRules, r)
	}
	return m.Backend.Apply(intent)
}

func decodeRule(raw []byte, r *ForwardRule) error {
	if err := jsonUnmarshal(raw, r); err != nil {
		return err
	}
	if r.Action == "" {
		r.Action = "accept"
	}
	return nil
}

// RenderNFTScript renders a minimal nftables script for inspection/tests.
func RenderNFTScript(intent Intent) string {
	var b strings.Builder
	b.WriteString("table inet wiremesh {\n")
	setNames := make([]string, 0, len(intent.MemberSets))
	for setName := range intent.MemberSets {
		setNames = append(setNames, setName)
	}
	sort.Strings(setNames)
	for _, setName := range setNames {
		addrs := intent.MemberSets[setName]
		fmt.Fprintf(&b, "  set %s { type ipv4_addr; elements = { %s } }\n", sanitize(setName), strings.Join(addrs, ", "))
	}
	b.WriteString("  chain wiremesh_forward {\n")
	for _, r := range intent.ForwardRules {
		fmt.Fprintf(&b, "    ip saddr @%s ip daddr @%s %s\n", sanitize(r.SourceSet), sanitize(r.DestinationSet), r.Action)
	}
	b.WriteString("    counter drop\n  }\n")
	iface := intent.InterfaceName
	if iface == "" {
		iface = "wgmesh0"
	}
	fmt.Fprintf(&b, "  chain forward {\n    type filter hook forward priority filter; policy accept;\n    iifname %q oifname %q jump wiremesh_forward\n  }\n}\n", iface, iface)
	return b.String()
}

func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			return r
		}
		return '_'
	}, s)
}

func jsonUnmarshal(b []byte, v any) error {
	return jsonDecoder(b, v)
}
