// Package icmp builds the three Anylink ICMPv4 error messages required by §5.8 (T01).
// No goroutines. Rate limiting is evaluated synchronously by the caller-supplied limiter.
package icmp

import (
	"encoding/binary"
	"net/netip"

	"anylink/internal/dataplane/packet"
)

// ICMPv4 types/codes used by Anylink.
const (
	TypeDestUnreach = 3
	CodeHostUnreach = 1
	CodeFragNeeded  = 4

	TypeTimeExceeded = 11
	CodeTTLExceeded  = 0
)

// Message is a fully formed IPv4+ICMP error packet ready to be routed via the FIB.
type Message struct {
	Type       uint8
	Code       uint8
	Raw        []byte // complete IPv4 datagram
	Src        netip.Addr
	Dst        netip.Addr
	NextHopMTU uint16 // only set for Frag Needed; else 0
}

// Limiter decides whether an ICMP error may be emitted. Implementations must be
// goroutine-free for T01 (plain counters / wall-clock checks are fine).
type Limiter interface {
	Allow(kind string, src netip.Addr) bool
}

// AllowAll is a limiter that never suppresses ICMP (tests / uncontrolled paths).
type AllowAll struct{}

func (AllowAll) Allow(string, netip.Addr) bool { return true }

// BuildParams carries inputs for ICMP error generation (§5.8).
type BuildParams struct {
	SelfOverlay netip.Addr
	Original    *packet.IPv4Packet // the packet that triggered the error (inner)
	Limiter     Limiter
}

func quoteOriginal(orig *packet.IPv4Packet) []byte {
	// Original IPv4 header + at least first 8 bytes of payload (§5.8).
	n := orig.HeaderLen + 8
	if n > len(orig.Raw) {
		n = len(orig.Raw)
	}
	if n < orig.HeaderLen {
		n = orig.HeaderLen
	}
	out := make([]byte, n)
	copy(out, orig.Raw[:n])
	return out
}

func isICMPError(orig *packet.IPv4Packet) bool {
	if orig == nil || orig.Protocol != packet.ProtoICMP || len(orig.Payload) < 1 {
		return false
	}
	t := orig.Payload[0]
	// ICMP error types that must not generate further ICMP errors.
	switch t {
	case TypeDestUnreach, TypeTimeExceeded, 12 /* Parameter Problem */, 4 /* Source Quench */ :
		return true
	default:
		return false
	}
}

func rejectSource(src netip.Addr) bool {
	if !src.IsValid() || !src.Is4() {
		return true
	}
	return src.IsUnspecified() || src.IsMulticast() || src.IsLinkLocalUnicast() || src.IsLoopback()
}

func canEmit(p BuildParams, kind string) bool {
	if p.Original == nil || !p.SelfOverlay.Is4() {
		return false
	}
	if rejectSource(p.Original.Src) {
		return false
	}
	if p.Original.Dst.IsMulticast() || p.Original.Dst.IsUnspecified() {
		return false
	}
	if isICMPError(p.Original) {
		return false // §5.8: do not ICMP-error an ICMP error
	}
	lim := p.Limiter
	if lim == nil {
		lim = AllowAll{}
	}
	return lim.Allow(kind, p.Original.Src)
}

func buildICMP(p BuildParams, typ, code uint8, mtu uint16, kind string) (*Message, bool) {
	if !canEmit(p, kind) {
		return nil, false
	}
	quoted := quoteOriginal(p.Original)
	icmpLen := 8 + len(quoted)
	icmp := make([]byte, icmpLen)
	icmp[0] = typ
	icmp[1] = code
	if typ == TypeDestUnreach && code == CodeFragNeeded {
		binary.BigEndian.PutUint16(icmp[6:8], mtu)
	}
	copy(icmp[8:], quoted)
	binary.BigEndian.PutUint16(icmp[2:4], 0)
	binary.BigEndian.PutUint16(icmp[2:4], checksum(icmp))

	total := 20 + len(icmp)
	ip := make([]byte, total)
	ip[0] = 0x45
	binary.BigEndian.PutUint16(ip[2:4], uint16(total))
	ip[8] = 64
	ip[9] = packet.ProtoICMP
	src4 := p.SelfOverlay.As4()
	dst4 := p.Original.Src.As4()
	copy(ip[12:16], src4[:])
	copy(ip[16:20], dst4[:])
	copy(ip[20:], icmp)
	binary.BigEndian.PutUint16(ip[10:12], 0)
	binary.BigEndian.PutUint16(ip[10:12], packet.HeaderChecksum(ip[:20]))

	return &Message{
		Type:       typ,
		Code:       code,
		Raw:        ip,
		Src:        p.SelfOverlay,
		Dst:        p.Original.Src,
		NextHopMTU: mtu,
	}, true
}

// HostUnreachable builds ICMP Destination Unreachable / Host Unreachable.
func HostUnreachable(p BuildParams) (*Message, bool) {
	return buildICMP(p, TypeDestUnreach, CodeHostUnreach, 0, "host_unreachable")
}

// FragmentationNeeded builds ICMP Dest Unreach / Frag Needed with next-hop MTU = overlay_mtu (§5.4).
func FragmentationNeeded(p BuildParams, overlayMTU uint16) (*Message, bool) {
	return buildICMP(p, TypeDestUnreach, CodeFragNeeded, overlayMTU, "frag_needed")
}

// TimeExceeded builds ICMP Time Exceeded / TTL exceeded in transit.
func TimeExceeded(p BuildParams) (*Message, bool) {
	return buildICMP(p, TypeTimeExceeded, CodeTTLExceeded, 0, "time_exceeded")
}

func checksum(b []byte) uint16 {
	var sum uint32
	for i := 0; i+1 < len(b); i += 2 {
		sum += uint32(binary.BigEndian.Uint16(b[i : i+2]))
	}
	if len(b)%2 == 1 {
		sum += uint32(b[len(b)-1]) << 8
	}
	for sum > 0xffff {
		sum = (sum & 0xffff) + (sum >> 16)
	}
	return ^uint16(sum)
}
