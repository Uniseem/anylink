// Package packet provides a strict IPv4 parser for Anylink dataplane (T01 / §31.3).
// No unsafe casts, no goroutines, no TUN/WireGuard/routing.
package packet

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
)

// Stable error codes (§31.3).
const (
	CodePacketTooShort             = "packet_too_short"
	CodeInvalidIPv4Version         = "invalid_ipv4_version"
	CodeInvalidIHL                 = "invalid_ihl"
	CodeInvalidTotalLength         = "invalid_total_length"
	CodeInvalidChecksum            = "invalid_checksum"
	CodeUnsupportedFragment        = "unsupported_fragment"
	CodeUnsupportedProtocol        = "unsupported_protocol"
	CodeInvalidOverlaySource       = "invalid_overlay_source"
	CodeInvalidOverlayDestination  = "invalid_overlay_destination"
)

// Error is a stable, comparable parser / validation error.
type Error struct {
	Code string
}

func (e *Error) Error() string { return e.Code }

func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	if !ok {
		return false
	}
	return e.Code == t.Code
}

func errCode(code string) *Error { return &Error{Code: code} }

// IPv4Packet is the §31.3 parser result. Raw and Payload reference the input
// buffer; callers must not mutate input while using the result unless they copy.
type IPv4Packet struct {
	HeaderLen int
	TotalLen  int
	TTL       uint8
	Protocol  uint8
	Src       netip.Addr
	Dst       netip.Addr
	DF        bool
	Raw       []byte
	Payload   []byte
}

// Well-known IPv4 protocol numbers used by Anylink.
const (
	ProtoICMP   = 1
	ProtoIPinIP = 4
	ProtoProbe  = 253 // LinkProbe (§5.4.1)
)

const (
	ihlMin             = 5
	headerMinBytes     = 20
	flagMF             = 0x2000
	flagDF             = 0x4000
	fragOffsetMask     = 0x1FFF
)

// ParseIPv4 validates and parses a single IPv4 packet.
// v1 rejects all fragments (MF=1 or fragment offset != 0).
func ParseIPv4(b []byte) (*IPv4Packet, error) {
	if len(b) < headerMinBytes {
		return nil, errCode(CodePacketTooShort)
	}
	version := b[0] >> 4
	if version != 4 {
		return nil, errCode(CodeInvalidIPv4Version)
	}
	ihl := int(b[0] & 0x0F)
	if ihl < ihlMin {
		return nil, errCode(CodeInvalidIHL)
	}
	headerLen := ihl * 4
	if len(b) < headerLen {
		return nil, errCode(CodePacketTooShort)
	}
	totalLen := int(binary.BigEndian.Uint16(b[2:4]))
	if totalLen < headerLen || totalLen > len(b) {
		return nil, errCode(CodeInvalidTotalLength)
	}
	// Truncate trailing junk beyond TotalLen (§31.3: total length must match buffer use).
	raw := b[:totalLen]

	frag := binary.BigEndian.Uint16(raw[6:8])
	if frag&flagMF != 0 || frag&fragOffsetMask != 0 {
		return nil, errCode(CodeUnsupportedFragment)
	}

	if !validChecksum(raw[:headerLen]) {
		return nil, errCode(CodeInvalidChecksum)
	}

	var srcBytes, dstBytes [4]byte
	copy(srcBytes[:], raw[12:16])
	copy(dstBytes[:], raw[16:20])
	src, ok := netip.AddrFromSlice(srcBytes[:])
	if !ok || !src.Is4() {
		return nil, errCode(CodePacketTooShort)
	}
	dst, ok := netip.AddrFromSlice(dstBytes[:])
	if !ok || !dst.Is4() {
		return nil, errCode(CodePacketTooShort)
	}

	return &IPv4Packet{
		HeaderLen: headerLen,
		TotalLen:  totalLen,
		TTL:       raw[8],
		Protocol:  raw[9],
		Src:       src,
		Dst:       dst,
		DF:        frag&flagDF != 0,
		Raw:       raw,
		Payload:   raw[headerLen:],
	}, nil
}

// ValidateOverlayAddresses checks inner overlay src/dst against the overlay CIDR (§5.5/§5.6).
func ValidateOverlayAddresses(src, dst netip.Addr, overlay netip.Prefix) error {
	if !overlay.IsValid() || !overlay.Addr().Is4() {
		return errCode(CodeInvalidOverlayDestination)
	}
	if !src.Is4() || !overlay.Contains(src) || src.IsUnspecified() || src.IsMulticast() || src.IsLinkLocalUnicast() {
		return errCode(CodeInvalidOverlaySource)
	}
	if !dst.Is4() || !overlay.Contains(dst) {
		return errCode(CodeInvalidOverlayDestination)
	}
	return nil
}

// ValidateHostSource requires inner.src == self overlay (§5.6).
func ValidateHostSource(src, self netip.Addr) error {
	if !src.Is4() || src != self {
		return errCode(CodeInvalidOverlaySource)
	}
	return nil
}

// RequireProtocol returns unsupported_protocol when p.Protocol != want.
func RequireProtocol(p *IPv4Packet, want uint8) error {
	if p == nil {
		return errCode(CodePacketTooShort)
	}
	if p.Protocol != want {
		return errCode(CodeUnsupportedProtocol)
	}
	return nil
}

// HeaderChecksum computes the IPv4 header checksum for a header with checksum field zeroed or ignored.
func HeaderChecksum(header []byte) uint16 {
	var sum uint32
	for i := 0; i+1 < len(header); i += 2 {
		if i == 10 {
			continue // skip checksum field
		}
		sum += uint32(binary.BigEndian.Uint16(header[i : i+2]))
	}
	if len(header)%2 == 1 {
		sum += uint32(header[len(header)-1]) << 8
	}
	for sum > 0xffff {
		sum = (sum & 0xffff) + (sum >> 16)
	}
	return ^uint16(sum)
}

func validChecksum(header []byte) bool {
	var sum uint32
	for i := 0; i+1 < len(header); i += 2 {
		sum += uint32(binary.BigEndian.Uint16(header[i : i+2]))
	}
	if len(header)%2 == 1 {
		sum += uint32(header[len(header)-1]) << 8
	}
	for sum > 0xffff {
		sum = (sum & 0xffff) + (sum >> 16)
	}
	return uint16(sum) == 0xffff
}

// SetTTL writes TTL and refreshes the header checksum in place on a mutable copy of Raw.
func SetTTL(pkt *IPv4Packet, ttl uint8) error {
	if pkt == nil || len(pkt.Raw) < pkt.HeaderLen || pkt.HeaderLen < headerMinBytes {
		return errCode(CodePacketTooShort)
	}
	pkt.Raw[8] = ttl
	pkt.TTL = ttl
	binary.BigEndian.PutUint16(pkt.Raw[10:12], 0)
	sum := HeaderChecksum(pkt.Raw[:pkt.HeaderLen])
	binary.BigEndian.PutUint16(pkt.Raw[10:12], sum)
	return nil
}

// DecrementTTL applies §5.7 transit TTL rules. Returns false if the packet must be dropped
// (ttl <= 1) so the caller can emit Time Exceeded.
func DecrementTTL(pkt *IPv4Packet) (ok bool, err error) {
	if pkt == nil {
		return false, errCode(CodePacketTooShort)
	}
	if pkt.TTL <= 1 {
		return false, nil
	}
	return true, SetTTL(pkt, pkt.TTL-1)
}

// CodeOf extracts the stable code from an error.
func CodeOf(err error) string {
	var pe *Error
	if errors.As(err, &pe) {
		return pe.Code
	}
	return fmt.Sprintf("%v", err)
}
