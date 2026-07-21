// Package ipip builds and unwraps IP-in-IP (protocol 4) outer headers for Anylink.
package ipip

import (
	"encoding/binary"
	"errors"
	"net/netip"

	"anylink/internal/dataplane/packet"
)

var (
	ErrNotIPinIP = errors.New("ipip: not protocol 4")
)

// Encapsulate wraps inner (complete IPv4 datagram) in a new IP-in-IP outer header.
func Encapsulate(selfTransport, nextHopTransport netip.Addr, inner []byte) ([]byte, error) {
	if !selfTransport.Is4() || !nextHopTransport.Is4() {
		return nil, errors.New("ipip: transport must be IPv4")
	}
	total := 20 + len(inner)
	out := make([]byte, total)
	out[0] = 0x45
	binary.BigEndian.PutUint16(out[2:4], uint16(total))
	binary.BigEndian.PutUint16(out[6:8], 0x4000) // DF
	out[8] = 64
	out[9] = packet.ProtoIPinIP
	s, d := selfTransport.As4(), nextHopTransport.As4()
	copy(out[12:16], s[:])
	copy(out[16:20], d[:])
	copy(out[20:], inner)
	binary.BigEndian.PutUint16(out[10:12], 0)
	binary.BigEndian.PutUint16(out[10:12], packet.HeaderChecksum(out[:20]))
	return out, nil
}

// Decapsulate validates outer is IP-in-IP and returns the inner datagram bytes.
func Decapsulate(outer *packet.IPv4Packet) ([]byte, error) {
	if outer == nil {
		return nil, errors.New(packet.CodePacketTooShort)
	}
	if outer.Protocol != packet.ProtoIPinIP {
		return nil, ErrNotIPinIP
	}
	return outer.Payload, nil
}
