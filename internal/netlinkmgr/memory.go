package netlinkmgr

import (
	"fmt"
	"sync"
)

// MemoryBackend records netlink intent for tests.
type MemoryBackend struct {
	mu     sync.Mutex
	links  map[string]LinkState
	global map[string]string
}

func NewMemoryBackend() *MemoryBackend {
	return &MemoryBackend{
		links:  map[string]LinkState{},
		global: map[string]string{},
	}
}

func (m *MemoryBackend) Apply(intent NetlinkIntent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if intent.Link.Name == "" {
		return fmt.Errorf("netlinkmgr: link name required")
	}
	addrs := make([]string, 0, len(intent.Addresses))
	for _, a := range intent.Addresses {
		addrs = append(addrs, a.Prefix)
	}
	st := LinkState{
		Name: intent.Link.Name, MTU: intent.Link.MTU,
		Addresses: addrs, Routes: append([]RouteSpec(nil), intent.Routes...),
		Sysctl: map[string]string{},
	}
	for _, s := range intent.Sysctl {
		if s.Key == "net.ipv4.ip_forward" {
			m.global[s.Key] = s.Value
		} else {
			st.Sysctl[s.Key] = s.Value
		}
	}
	m.links[intent.Link.Name] = st
	return nil
}

func (m *MemoryBackend) State(linkName string) (*LinkState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, ok := m.links[linkName]
	if !ok {
		return nil, fmt.Errorf("netlinkmgr: link %q not found", linkName)
	}
	out := st
	out.Sysctl = map[string]string{}
	for k, v := range st.Sysctl {
		out.Sysctl[k] = v
	}
	if v, ok := m.global["net.ipv4.ip_forward"]; ok {
		out.Sysctl["net.ipv4.ip_forward"] = v
	}
	return &out, nil
}
