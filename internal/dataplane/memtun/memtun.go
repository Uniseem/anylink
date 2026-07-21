// Package memtun implements an in-memory WireGuard TUN device and bounded
// packet queues for Anylink (T02 / §31.1–§31.2).
package memtun

import (
	"os"
	"sync"
	"sync/atomic"
	"time"

	"golang.zx2c4.com/wireguard/tun"
)

// Default queue capacities (§31.2).
const (
	DefaultOSTunToForwarder  = 1024
	DefaultWGTunToForwarder  = 1024
	DefaultForwarderToWG     = 1024
	DefaultICMPGeneration    = 256
	DefaultBatchSize         = 128
	DefaultName              = "anylink-memtun"
)

// QueueStats holds independent counters for one queue (§31.2).
type QueueStats struct {
	Enqueued  atomic.Uint64
	Dequeued  atomic.Uint64
	Dropped   atomic.Uint64
	Warnings  atomic.Uint64
}

// PacketQueue is a bounded packet queue that drops newest when full (§31.2).
type PacketQueue struct {
	name     string
	cap      int
	mu       sync.Mutex
	cond     *sync.Cond
	buf      [][]byte
	closed   bool
	stats    QueueStats
	lastWarn atomic.Int64 // unix nano of last aggregated warning
}

// NewPacketQueue creates a bounded queue. capacity must be > 0.
func NewPacketQueue(name string, capacity int) *PacketQueue {
	if capacity <= 0 {
		capacity = 1
	}
	q := &PacketQueue{
		name: name,
		cap:  capacity,
		buf:  make([][]byte, 0, capacity),
	}
	q.cond = sync.NewCond(&q.mu)
	return q
}

// Cap returns the queue capacity.
func (q *PacketQueue) Cap() int { return q.cap }

// Stats returns a pointer to live counters.
func (q *PacketQueue) Stats() *QueueStats { return &q.stats }

// TryEnqueue copies pkt into the queue. If full, drops the new packet (drop newest)
// and returns false. Never blocks. Closed queues reject with false.
func (q *PacketQueue) TryEnqueue(pkt []byte) bool {
	cp := make([]byte, len(pkt))
	copy(cp, pkt)

	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return false
	}
	if len(q.buf) >= q.cap {
		q.stats.Dropped.Add(1)
		q.maybeWarnLocked()
		return false
	}
	q.buf = append(q.buf, cp)
	q.stats.Enqueued.Add(1)
	q.cond.Signal()
	return true
}

func (q *PacketQueue) maybeWarnLocked() {
	now := time.Now().UnixNano()
	prev := q.lastWarn.Load()
	if now-prev < int64(time.Second) {
		return
	}
	if q.lastWarn.CompareAndSwap(prev, now) {
		q.stats.Warnings.Add(1)
		// Intentionally no log dependency in T02; counter is the observable.
	}
}

// Dequeue blocks until a packet is available or the queue is closed.
// On close with empty buffer, returns nil, false.
func (q *PacketQueue) Dequeue() ([]byte, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.buf) == 0 && !q.closed {
		q.cond.Wait()
	}
	if len(q.buf) == 0 {
		return nil, false
	}
	pkt := q.buf[0]
	q.buf[0] = nil
	q.buf = q.buf[1:]
	q.stats.Dequeued.Add(1)
	return pkt, true
}

// TryDequeue is non-blocking.
func (q *PacketQueue) TryDequeue() ([]byte, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.buf) == 0 {
		return nil, false
	}
	pkt := q.buf[0]
	q.buf[0] = nil
	q.buf = q.buf[1:]
	q.stats.Dequeued.Add(1)
	return pkt, true
}

// Len returns the current depth.
func (q *PacketQueue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.buf)
}

// Close unblocks waiters. Idempotent.
func (q *PacketQueue) Close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	q.closed = true
	q.cond.Broadcast()
}

// MemTUN is an in-memory tun.Device.
//
//	Read  = Anylink → WireGuard (plaintext outer to encrypt)
//	Write = WireGuard → Anylink (decrypted plaintext outer)
type MemTUN struct {
	name      string
	mtu       int
	batchSize int

	toWG   *PacketQueue // forwarder_to_wg
	fromWG *PacketQueue // wg_tun_to_forwarder

	events    chan tun.Event
	closeOnce sync.Once
	closed    atomic.Bool
}

// Config configures MemTUN.
type Config struct {
	Name           string
	MTU            int
	BatchSize      int
	ToWGCapacity   int // default DefaultForwarderToWG
	FromWGCapacity int // default DefaultWGTunToForwarder
}

// New creates a MemTUN and emits EventUp.
func New(cfg Config) *MemTUN {
	if cfg.Name == "" {
		cfg.Name = DefaultName
	}
	if cfg.MTU <= 0 {
		cfg.MTU = 1300 // wg_plaintext_mtu default for overlay_mtu 1280
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = DefaultBatchSize
	}
	if cfg.ToWGCapacity <= 0 {
		cfg.ToWGCapacity = DefaultForwarderToWG
	}
	if cfg.FromWGCapacity <= 0 {
		cfg.FromWGCapacity = DefaultWGTunToForwarder
	}
	m := &MemTUN{
		name:      cfg.Name,
		mtu:       cfg.MTU,
		batchSize: cfg.BatchSize,
		toWG:      NewPacketQueue("forwarder_to_wg", cfg.ToWGCapacity),
		fromWG:    NewPacketQueue("wg_tun_to_forwarder", cfg.FromWGCapacity),
		events:    make(chan tun.Event, 4),
	}
	m.events <- tun.EventUp
	return m
}

// Compile-time interface check against pinned wireguard-go.
var _ tun.Device = (*MemTUN)(nil)

// InjectOutbound copies a packet for WireGuard to Read (Anylink → WG).
func (m *MemTUN) InjectOutbound(pkt []byte) bool {
	if m.closed.Load() {
		return false
	}
	return m.toWG.TryEnqueue(pkt)
}

// ReceiveInbound copies the next decrypted packet from WireGuard Write into dst.
// Returns length, true; or 0, false if closed and empty.
func (m *MemTUN) ReceiveInbound(dst []byte) (int, bool) {
	pkt, ok := m.fromWG.Dequeue()
	if !ok {
		return 0, false
	}
	n := copy(dst, pkt)
	return n, true
}

// TryReceiveInbound is non-blocking.
func (m *MemTUN) TryReceiveInbound(dst []byte) (int, bool) {
	pkt, ok := m.fromWG.TryDequeue()
	if !ok {
		return 0, false
	}
	return copy(dst, pkt), true
}

// ToWGQueue exposes the outbound queue for stats/tests.
func (m *MemTUN) ToWGQueue() *PacketQueue { return m.toWG }

// FromWGQueue exposes the inbound queue for stats/tests.
func (m *MemTUN) FromWGQueue() *PacketQueue { return m.fromWG }

func (m *MemTUN) File() *os.File { return nil }

func (m *MemTUN) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	if m.closed.Load() {
		return 0, os.ErrClosed
	}
	if len(bufs) == 0 {
		return 0, nil
	}
	if len(sizes) < len(bufs) {
		return 0, os.ErrInvalid
	}
	n := 0
	for n < len(bufs) && n < m.batchSize {
		var pkt []byte
		var ok bool
		if n == 0 {
			pkt, ok = m.toWG.Dequeue()
			if !ok {
				if m.closed.Load() {
					return 0, os.ErrClosed
				}
				return 0, os.ErrClosed
			}
		} else {
			pkt, ok = m.toWG.TryDequeue()
			if !ok {
				break
			}
		}
		if offset > len(bufs[n]) {
			return n, os.ErrInvalid
		}
		sizes[n] = copy(bufs[n][offset:], pkt)
		n++
		if m.closed.Load() {
			break
		}
	}
	return n, nil
}

func (m *MemTUN) Write(bufs [][]byte, offset int) (int, error) {
	if m.closed.Load() {
		return 0, os.ErrClosed
	}
	written := 0
	for _, buf := range bufs {
		if m.closed.Load() {
			if written == 0 {
				return 0, os.ErrClosed
			}
			return written, nil
		}
		if offset > len(buf) {
			return written, os.ErrInvalid
		}
		pkt := buf[offset:]
		// Must copy; cannot retain upstream temporary slice (§31.1).
		_ = m.fromWG.TryEnqueue(pkt)
		written++
	}
	return written, nil
}

func (m *MemTUN) MTU() (int, error) {
	if m.closed.Load() {
		return 0, os.ErrClosed
	}
	return m.mtu, nil
}

func (m *MemTUN) Name() (string, error) {
	if m.closed.Load() {
		return "", os.ErrClosed
	}
	return m.name, nil
}

func (m *MemTUN) Events() <-chan tun.Event { return m.events }

func (m *MemTUN) Close() error {
	m.closeOnce.Do(func() {
		m.closed.Store(true)
		m.toWG.Close()
		m.fromWG.Close()
		select {
		case m.events <- tun.EventDown:
		default:
		}
		close(m.events)
	})
	return nil
}

func (m *MemTUN) BatchSize() int { return m.batchSize }
