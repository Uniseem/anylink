package netlinkmgr

import (
	"fmt"
	"net"
	"strings"
)

// AddressSpec is a /32 address on an interface.
type AddressSpec struct {
	Interface string
	Prefix    string
}

// RouteSpec is a kernel route with preferred source.
type RouteSpec struct {
	Destination     string
	Device          string
	PreferredSource string
}

// LinkSpec is interface metadata to apply.
type LinkSpec struct {
	Name string
	MTU  int
}

// SysctlSpec is a proc/sys knob (§16.3).
type SysctlSpec struct {
	Key   string
	Value string
}

// LinkState is observed netlink state for tests/metrics.
type LinkState struct {
	Name      string
	MTU       int
	Addresses []string
	Routes    []RouteSpec
	Sysctl    map[string]string
}

// NetlinkIntent is backend-neutral desired networking state.
type NetlinkIntent struct {
	Link      LinkSpec
	Addresses []AddressSpec
	Routes    []RouteSpec
	Sysctl    []SysctlSpec
}

// ParseCIDR validates and parses a CIDR string.
func ParseCIDR(cidr string) (*net.IPNet, error) {
	_, n, err := net.ParseCIDR(strings.TrimSpace(cidr))
	if err != nil {
		return nil, err
	}
	return n, nil
}

// ValidateAddress32 ensures overlay/transport addresses use /32 (§5.2).
func ValidateAddress32(cidr string) error {
	n, err := ParseCIDR(cidr)
	if err != nil {
		return err
	}
	ones, bits := n.Mask.Size()
	if ones != 32 || bits != 32 {
		return fmt.Errorf("netlinkmgr: address must be /32, got %s", cidr)
	}
	return nil
}
