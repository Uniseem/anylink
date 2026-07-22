package firewallmgr

import "sync"

// MemoryBackend stores firewall intent for tests.
type MemoryBackend struct {
	mu     sync.Mutex
	intent Intent
}

func NewMemoryBackend() *MemoryBackend { return &MemoryBackend{} }

func (m *MemoryBackend) Apply(intent Intent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.intent = intent
	return nil
}

func (m *MemoryBackend) State() (*Intent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := Intent{MemberSets: map[string][]string{}, ForwardRules: append([]ForwardRule(nil), m.intent.ForwardRules...)}
	for k, v := range m.intent.MemberSets {
		cp := append([]string(nil), v...)
		out.MemberSets[k] = cp
	}
	return &out, nil
}
