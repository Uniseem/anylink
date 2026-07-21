// Package overlaytun provides the host Overlay TUN edge and forwarder bridge (§5.3 / §5.9).
package overlaytun

import (
	"context"
	"errors"
	"net/netip"
	"sync"
	"time"

	"anylink/internal/dataplane/forwarder"
	"anylink/internal/dataplane/memtun"
)

var ErrUnsupportedPlatform = errors.New("overlaytun: Overlay TUN requires Linux")

// Config for creating an Overlay TUN (§5.3).
type Config struct {
	Name        string // default anylink0
	Addr        netip.Prefix
	OverlayCIDR netip.Prefix
	MTU         int
	// SkipNetlink skips ip addr/route configuration (device only).
	SkipNetlink bool
}

// PacketIO is the minimal Overlay TUN surface used by the bridge.
type PacketIO interface {
	Name() string
	ReadPacket(buf []byte) (int, error)
	WritePacket(pkt []byte) (int, error)
	Close() error
}

// BridgeStatus is exported for healthz.
type BridgeStatus struct {
	Running bool   `json:"running"`
	Overlay string `json:"overlay,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// StartBridge pumps Overlay TUN <-> MemTUN via Forwarder until stop() or overlay/mem close.
func StartBridge(ctx context.Context, overlay PacketIO, mem *memtun.MemTUN, fwd *forwarder.Forwarder) (stop func(), status BridgeStatus) {
	if overlay == nil || mem == nil || fwd == nil {
		return func() {}, BridgeStatus{Reason: "nil_component"}
	}
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		buf := make([]byte, 65535)
		for {
			select {
			case <-ctx.Done():
				return
			default:
			}
			n, err := overlay.ReadPacket(buf)
			if err != nil {
				return
			}
			if n <= 0 {
				continue
			}
			raw := append([]byte(nil), buf[:n]...)
			toWG, icmpOut := fwd.HandleHostPacket(raw)
			for _, p := range toWG {
				_ = mem.InjectOutbound(p)
			}
			for _, p := range icmpOut {
				_, _ = overlay.WritePacket(p)
			}
		}
	}()

	go func() {
		defer wg.Done()
		buf := make([]byte, 65535)
		for {
			select {
			case <-ctx.Done():
				return
			default:
			}
			n, ok := mem.TryReceiveInbound(buf)
			if !ok {
				// empty or closed — wait briefly so cancel can be observed
				select {
				case <-ctx.Done():
					return
				case <-time.After(10 * time.Millisecond):
					if mem.FromWGQueue() != nil && memClosed(mem) {
						return
					}
					continue
				}
			}
			if n <= 0 {
				continue
			}
			raw := append([]byte(nil), buf[:n]...)
			toWG, local := fwd.HandleWGPlaintext(raw)
			for _, p := range toWG {
				_ = mem.InjectOutbound(p)
			}
			if len(local) > 0 {
				_, _ = overlay.WritePacket(local)
			}
		}
	}()

	stop = func() {
		cancel()
		_ = overlay.Close()
		wg.Wait()
	}
	return stop, BridgeStatus{Running: true, Overlay: overlay.Name()}
}

func memClosed(mem *memtun.MemTUN) bool {
	// Probe: TryDequeue on closed empty queue returns false; also Name fails when closed.
	_, err := mem.Name()
	return err != nil
}
