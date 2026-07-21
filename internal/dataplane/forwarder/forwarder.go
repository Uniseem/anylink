// Package forwarder implements a minimal userspace forwarder for the T04 dataplane spike:
// IP-in-IP encap/decap, LinkProbe handling, and exact next-hop by destination overlay.
package forwarder

import (
	"net/netip"
	"sync/atomic"

	"anylink/internal/dataplane/icmp"
	"anylink/internal/dataplane/ipip"
	"anylink/internal/dataplane/linkprobe"
	"anylink/internal/dataplane/packet"
)

// NextHop maps a destination overlay /32 to a transport next hop and link id.
type NextHop struct {
	ViaTransport netip.Addr
	LinkID       uint64
}

// Config is immutable forwarder configuration for the spike.
type Config struct {
	SelfOverlay   netip.Addr
	SelfTransport netip.Addr
	OverlayCIDR   netip.Prefix
	OverlayMTU    int
	// Peers keyed by remote transport address.
	Peers map[netip.Addr]struct{}
	// FIB keyed by destination overlay.
	FIB map[netip.Addr]NextHop
}

// Counters are drop / forward stats.
type Counters struct {
	Forwarded          atomic.Uint64
	DeliveredLocal     atomic.Uint64
	DropParse          atomic.Uint64
	DropNoRoute        atomic.Uint64
	DropPeer           atomic.Uint64
	DropMTU            atomic.Uint64
	DropProto          atomic.Uint64
	ProbeHandled       atomic.Uint64
	ICMPHostUnreach    atomic.Uint64
	ICMPFragNeeded     atomic.Uint64
	ICMPTimeExceeded   atomic.Uint64
}

// Forwarder is not concurrency-safe for Config mutation; hot path uses atomic counters only.
type Forwarder struct {
	cfg Config
	C   Counters
}

func New(cfg Config) *Forwarder {
	if cfg.Peers == nil {
		cfg.Peers = map[netip.Addr]struct{}{}
	}
	if cfg.FIB == nil {
		cfg.FIB = map[netip.Addr]NextHop{}
	}
	if cfg.OverlayMTU <= 0 {
		cfg.OverlayMTU = 1280
	}
	return &Forwarder{cfg: cfg}
}

// InjectOutbound is implemented by MemTUN (or test double).
type InjectOutbound interface {
	InjectOutbound(pkt []byte) bool
}

// HandleWGPlaintext processes a decrypted WG outer packet (MemTUN Write path).
// Returns optional packets to inject back toward WG (probe responses) and/or
// an inner packet delivered locally.
func (f *Forwarder) HandleWGPlaintext(raw []byte) (toWG [][]byte, localInner []byte) {
	outer, err := packet.ParseIPv4(raw)
	if err != nil {
		f.C.DropParse.Add(1)
		return nil, nil
	}
	if outer.Dst != f.cfg.SelfTransport {
		f.C.DropPeer.Add(1)
		return nil, nil
	}
	if _, ok := f.cfg.Peers[outer.Src]; !ok {
		f.C.DropPeer.Add(1)
		return nil, nil
	}
	switch outer.Protocol {
	case packet.ProtoProbe:
		p, err := linkprobe.ParsePayload(outer.Payload)
		if err != nil {
			f.C.DropParse.Add(1)
			return nil, nil
		}
		f.C.ProbeHandled.Add(1)
		if p.Kind == linkprobe.KindReq {
			resp, err := linkprobe.RespondOuter(f.cfg.SelfTransport, outer.Src, p)
			if err == nil {
				return [][]byte{resp}, nil
			}
		}
		return nil, nil
	case packet.ProtoIPinIP:
		innerRaw, err := ipip.Decapsulate(outer)
		if err != nil {
			f.C.DropParse.Add(1)
			return nil, nil
		}
		inner, err := packet.ParseIPv4(innerRaw)
		if err != nil {
			f.C.DropParse.Add(1)
			return nil, nil
		}
		if err := packet.ValidateOverlayAddresses(inner.Src, inner.Dst, f.cfg.OverlayCIDR); err != nil {
			f.C.DropParse.Add(1)
			return nil, nil
		}
		if inner.Dst == f.cfg.SelfOverlay {
			f.C.DeliveredLocal.Add(1)
			return nil, append([]byte(nil), inner.Raw...)
		}
		toWG, icmpOut := f.forwardInner(inner, true)
		// Overlay ICMP (TTL / no-route) must be forwarded toward the original source.
		for _, msg := range icmpOut {
			more, _ := f.HandleHostPacket(msg)
			toWG = append(toWG, more...)
		}
		return toWG, nil
	default:
		f.C.DropProto.Add(1)
		return nil, nil
	}
}

// HandleHostPacket processes a packet from the OS overlay TUN (§5.6/§5.7).
func (f *Forwarder) HandleHostPacket(raw []byte) (toWG [][]byte, icmpOut [][]byte) {
	inner, err := packet.ParseIPv4(append([]byte(nil), raw...))
	if err != nil {
		f.C.DropParse.Add(1)
		return nil, nil
	}
	if err := packet.ValidateHostSource(inner.Src, f.cfg.SelfOverlay); err != nil {
		f.C.DropParse.Add(1)
		return nil, nil
	}
	if !f.cfg.OverlayCIDR.Contains(inner.Dst) {
		f.C.DropParse.Add(1)
		return nil, nil
	}
	if inner.Dst == f.cfg.SelfOverlay {
		f.C.DeliveredLocal.Add(1)
		return nil, nil
	}
	if inner.TotalLen > f.cfg.OverlayMTU {
		f.C.DropMTU.Add(1)
		msg, ok := icmp.FragmentationNeeded(icmp.BuildParams{
			SelfOverlay: f.cfg.SelfOverlay,
			Original:    inner,
		}, uint16(f.cfg.OverlayMTU))
		if ok {
			f.C.ICMPFragNeeded.Add(1)
			return nil, [][]byte{msg.Raw}
		}
		return nil, nil
	}
	return f.forwardInner(inner, false)
}

func (f *Forwarder) forwardInner(inner *packet.IPv4Packet, transit bool) (toWG [][]byte, icmpOut [][]byte) {
	nh, ok := f.cfg.FIB[inner.Dst]
	if !ok {
		f.C.DropNoRoute.Add(1)
		msg, ok := icmp.HostUnreachable(icmp.BuildParams{
			SelfOverlay: f.cfg.SelfOverlay,
			Original:    inner,
		})
		if ok {
			f.C.ICMPHostUnreach.Add(1)
			return nil, [][]byte{msg.Raw}
		}
		return nil, nil
	}
	if _, ok := f.cfg.Peers[nh.ViaTransport]; !ok {
		f.C.DropPeer.Add(1)
		return nil, nil
	}
	if transit {
		okTTL, err := packet.DecrementTTL(inner)
		if err != nil {
			f.C.DropParse.Add(1)
			return nil, nil
		}
		if !okTTL {
			msg, ok := icmp.TimeExceeded(icmp.BuildParams{
				SelfOverlay: f.cfg.SelfOverlay,
				Original:    inner,
			})
			if ok {
				f.C.ICMPTimeExceeded.Add(1)
				return nil, [][]byte{msg.Raw}
			}
			return nil, nil
		}
	}
	outer, err := ipip.Encapsulate(f.cfg.SelfTransport, nh.ViaTransport, inner.Raw)
	if err != nil {
		f.C.DropParse.Add(1)
		return nil, nil
	}
	f.C.Forwarded.Add(1)
	return [][]byte{outer}, nil
}
