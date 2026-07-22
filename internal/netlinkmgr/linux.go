//go:build linux

package netlinkmgr

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/vishvananda/netlink"
)

// LinuxBackend applies netlink changes on Linux (T06).
type LinuxBackend struct{}

func NewLinuxBackend() (*LinuxBackend, error) { return &LinuxBackend{}, nil }

func (b *LinuxBackend) Apply(intent NetlinkIntent) error {
	if intent.Link.Name == "" {
		return fmt.Errorf("netlinkmgr: link name required")
	}
	link, err := netlink.LinkByName(intent.Link.Name)
	if err != nil {
		return fmt.Errorf("netlinkmgr: link %q: %w", intent.Link.Name, err)
	}
	if intent.Link.MTU > 0 && link.Attrs().MTU != intent.Link.MTU {
		if err := netlink.LinkSetMTU(link, intent.Link.MTU); err != nil {
			return err
		}
	}
	if err := b.syncAddresses(link, intent.Addresses); err != nil {
		return err
	}
	if err := b.syncRoutes(link, intent.Routes); err != nil {
		return err
	}
	for _, s := range intent.Sysctl {
		if err := writeSysctl(s.Key, s.Value); err != nil {
			return err
		}
	}
	return nil
}

func (b *LinuxBackend) syncAddresses(link netlink.Link, addrs []AddressSpec) error {
	existing, err := netlink.AddrList(link, netlink.FAMILY_V4)
	if err != nil {
		return err
	}
	desired := map[string]struct{}{}
	for _, spec := range addrs {
		if err := ValidateAddress32(spec.Prefix); err != nil {
			return err
		}
		n, err := ParseCIDR(spec.Prefix)
		if err != nil {
			return err
		}
		desired[n.String()] = struct{}{}
	}
	have := map[string]struct{}{}
	for _, a := range existing {
		if a.IPNet != nil {
			key := a.IPNet.String()
			have[key] = struct{}{}
			if _, keep := desired[key]; !keep {
				if err := netlink.AddrDel(link, &a); err != nil {
					return fmt.Errorf("netlinkmgr: remove stale address %s: %w", key, err)
				}
			}
		}
	}
	for _, spec := range addrs {
		n, err := ParseCIDR(spec.Prefix)
		if err != nil {
			return err
		}
		if _, ok := have[n.String()]; ok {
			continue
		}
		if err := netlink.AddrAdd(link, &netlink.Addr{IPNet: n}); err != nil {
			return err
		}
	}
	return nil
}

func (b *LinuxBackend) syncRoutes(link netlink.Link, routes []RouteSpec) error {
	const managedProtocol = netlink.RouteProtocol(99)
	desired := map[string]struct{}{}
	for _, r := range routes {
		dst, err := ParseCIDR(r.Destination)
		if err != nil {
			return err
		}
		route := &netlink.Route{LinkIndex: link.Attrs().Index, Dst: dst, Protocol: managedProtocol}
		if r.PreferredSource != "" {
			src := parseHostIP(r.PreferredSource)
			if src == nil {
				return fmt.Errorf("netlinkmgr: bad preferred source %q", r.PreferredSource)
			}
			route.Src = src
		}
		if err := netlink.RouteReplace(route); err != nil {
			return err
		}
		desired[routeKey(route)] = struct{}{}
	}
	existing, err := netlink.RouteList(link, netlink.FAMILY_V4)
	if err != nil {
		return err
	}
	for i := range existing {
		route := &existing[i]
		if route.Dst == nil || route.Protocol != managedProtocol {
			continue
		}
		if _, keep := desired[routeKey(route)]; keep {
			continue
		}
		if err := netlink.RouteDel(route); err != nil {
			return fmt.Errorf("netlinkmgr: remove stale route %s: %w", route.Dst, err)
		}
	}
	return nil
}

func routeKey(route *netlink.Route) string {
	if route == nil || route.Dst == nil {
		return ""
	}
	return route.Dst.String() + "|" + route.Src.String()
}

func (b *LinuxBackend) State(linkName string) (*LinkState, error) {
	link, err := netlink.LinkByName(linkName)
	if err != nil {
		return nil, err
	}
	addrs, err := netlink.AddrList(link, netlink.FAMILY_V4)
	if err != nil {
		return nil, err
	}
	routes, err := netlink.RouteList(link, netlink.FAMILY_V4)
	if err != nil {
		return nil, err
	}
	st := &LinkState{Name: linkName, MTU: link.Attrs().MTU, Sysctl: map[string]string{}}
	for _, a := range addrs {
		if a.IPNet != nil {
			st.Addresses = append(st.Addresses, a.IPNet.String())
		}
	}
	for _, r := range routes {
		if r.Dst == nil {
			continue
		}
		spec := RouteSpec{Destination: r.Dst.String(), Device: linkName}
		if r.Src != nil {
			spec.PreferredSource = r.Src.String()
		}
		st.Routes = append(st.Routes, spec)
	}
	return st, nil
}

func writeSysctl(key, value string) error {
	path := filepath.Join("/proc/sys", strings.ReplaceAll(key, ".", string(os.PathSeparator)))
	return os.WriteFile(path, []byte(value), 0o644)
}

func parseHostIP(s string) net.IP {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '/'); i >= 0 {
		s = s[:i]
	}
	return net.ParseIP(s)
}
