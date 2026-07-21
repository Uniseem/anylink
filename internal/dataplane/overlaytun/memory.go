package overlaytun

import (
	"io"
	"sync"
)

// MemoryOverlay is an in-process Overlay TUN double for tests (no CAP_NET_ADMIN).
type MemoryOverlay struct {
	mu      sync.Mutex
	name    string
	inbound chan []byte // host → forwarder (ReadPacket)
	closed  bool
}

func NewMemoryOverlay(name string) *MemoryOverlay {
	if name == "" {
		name = "mem-overlay"
	}
	return &MemoryOverlay{
		name:    name,
		inbound: make(chan []byte, 64),
	}
}

func (m *MemoryOverlay) Name() string { return m.name }

// InjectHost simulates a packet arriving from the host stack.
func (m *MemoryOverlay) InjectHost(pkt []byte) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return false
	}
	cp := append([]byte(nil), pkt...)
	select {
	case m.inbound <- cp:
		return true
	default:
		return false
	}
}

func (m *MemoryOverlay) ReadPacket(buf []byte) (int, error) {
	pkt, ok := <-m.inbound
	if !ok {
		return 0, io.EOF
	}
	return copy(buf, pkt), nil
}

func (m *MemoryOverlay) WritePacket(pkt []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return 0, io.ErrClosedPipe
	}
	// Delivered locally to "host"; discarded in memory double (counters cover path).
	return len(pkt), nil
}

func (m *MemoryOverlay) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}
	m.closed = true
	close(m.inbound)
	return nil
}
