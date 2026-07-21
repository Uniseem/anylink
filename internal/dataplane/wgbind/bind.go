// Package wgbind implements AnylinkBind: a conn.Bind wrapper that forces
// underlay PMTU/DF and exposes EMSGSIZE / Packet Too Big (§31.4, T03).
package wgbind

import (
	"errors"
	"sync"

	"golang.zx2c4.com/wireguard/conn"
)

var (
	// ErrPeekUnsupported means the inner Bind does not implement PeekLookAtSocketFd.
	// Per §31.4 this is a hard failure — no silent fallback to fragmentable UDP.
	ErrPeekUnsupported = errors.New("wgbind: inner Bind lacks PeekLookAtSocketFd")

	// ErrOptionFailed means a required PMTU/RECVERR socket option could not be set or verified.
	ErrOptionFailed = errors.New("wgbind: required UDP PMTU/RECVERR option failed")

	// ErrUnsupportedPlatform means AnylinkBind is not available on this OS (v1 is Linux-only).
	ErrUnsupportedPlatform = errors.New("wgbind: AnylinkBind requires Linux")
)

// UnderlayError is emitted on EMSGSIZE or async Packet Too Big (§31.4).
type UnderlayError struct {
	Endpoint      string
	AddressFamily int // 4 or 6
	AttemptedSize int
	KnownPMTU     int // 0 if unknown
	Err           error
}

// AnylinkBind wraps an inner conn.Bind that must implement PeekLookAtSocketFd.
type AnylinkBind struct {
	inner conn.Bind
	peek  conn.PeekLookAtSocketFd

	mu       sync.Mutex
	opened   bool
	closed   bool
	underlay chan UnderlayError
	drops    uint64

	// platform-specific fields live in linux file
	plat bindPlatform
}

var _ conn.Bind = (*AnylinkBind)(nil)

// New wraps inner. inner must implement PeekLookAtSocketFd or New returns ErrPeekUnsupported.
func New(inner conn.Bind) (*AnylinkBind, error) {
	if inner == nil {
		return nil, ErrPeekUnsupported
	}
	peek, ok := inner.(conn.PeekLookAtSocketFd)
	if !ok {
		return nil, ErrPeekUnsupported
	}
	return &AnylinkBind{
		inner:    inner,
		peek:     peek,
		underlay: make(chan UnderlayError, 64),
	}, nil
}

// UnderlayErrors returns the bounded side channel. Never blocks Send when full;
// overflow increments an internal drop counter.
func (b *AnylinkBind) UnderlayErrors() <-chan UnderlayError {
	return b.underlay
}

// UnderlayDrops returns how many UnderlayError events were coalesced/dropped.
func (b *AnylinkBind) UnderlayDrops() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.drops
}

func (b *AnylinkBind) emitUnderlay(e UnderlayError) {
	select {
	case b.underlay <- e:
	default:
		b.mu.Lock()
		b.drops++
		b.mu.Unlock()
	}
}

func (b *AnylinkBind) SetMark(mark uint32) error {
	return b.inner.SetMark(mark)
}

func (b *AnylinkBind) ParseEndpoint(s string) (conn.Endpoint, error) {
	return b.inner.ParseEndpoint(s)
}

func (b *AnylinkBind) BatchSize() int {
	return b.inner.BatchSize()
}
