// Package linkprobe implements Anylink MTU LinkProbe over WG plaintext (§5.4.1).
package linkprobe

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net/netip"

	"anylink/internal/dataplane/packet"
)

const (
	Magic      = "ANLKMTU1"
	Proto      = packet.ProtoProbe
	KindReq    = 1
	KindResp   = 2
	HeaderSize = 8 + 1 + 16 + 8 + 2 // magic+kind+probe_id+link_id+payload_len
)

var (
	ErrBadMagic   = errors.New("linkprobe: bad magic")
	ErrBadKind    = errors.New("linkprobe: bad kind")
	ErrTruncated  = errors.New("linkprobe: truncated")
	ErrBadLength  = errors.New("linkprobe: bad length")
)

// Probe is a decoded LinkProbe payload (without the IPv4 outer header).
type Probe struct {
	Kind      uint8
	ProbeID   [16]byte
	LinkID    uint64
	PayloadLen uint16
	Padding   []byte
}

// BuildOuter constructs a complete IPv4 datagram carrying a LinkProbe.
func BuildOuter(self, peer netip.Addr, kind uint8, probeID [16]byte, linkID uint64, padLen int) ([]byte, error) {
	if !self.Is4() || !peer.Is4() {
		return nil, errors.New("linkprobe: need IPv4 transport")
	}
	if kind != KindReq && kind != KindResp {
		return nil, ErrBadKind
	}
	payload := make([]byte, HeaderSize+padLen)
	copy(payload[0:8], Magic)
	payload[8] = kind
	copy(payload[9:25], probeID[:])
	binary.BigEndian.PutUint64(payload[25:33], linkID)
	binary.BigEndian.PutUint16(payload[33:35], uint16(padLen))
	// padding already zero

	total := 20 + len(payload)
	ip := make([]byte, total)
	ip[0] = 0x45
	binary.BigEndian.PutUint16(ip[2:4], uint16(total))
	binary.BigEndian.PutUint16(ip[6:8], 0x4000) // DF
	ip[8] = 1                                   // TTL=1
	ip[9] = Proto
	s4, d4 := self.As4(), peer.As4()
	copy(ip[12:16], s4[:])
	copy(ip[16:20], d4[:])
	copy(ip[20:], payload)
	binary.BigEndian.PutUint16(ip[10:12], 0)
	binary.BigEndian.PutUint16(ip[10:12], packet.HeaderChecksum(ip[:20]))
	return ip, nil
}

// ParsePayload parses the LinkProbe body (IPv4 payload).
func ParsePayload(b []byte) (*Probe, error) {
	if len(b) < HeaderSize {
		return nil, ErrTruncated
	}
	if string(b[0:8]) != Magic {
		return nil, ErrBadMagic
	}
	kind := b[8]
	if kind != KindReq && kind != KindResp {
		return nil, ErrBadKind
	}
	var id [16]byte
	copy(id[:], b[9:25])
	linkID := binary.BigEndian.Uint64(b[25:33])
	plen := binary.BigEndian.Uint16(b[33:35])
	if int(plen) != len(b)-HeaderSize {
		return nil, ErrBadLength
	}
	return &Probe{
		Kind:       kind,
		ProbeID:    id,
		LinkID:     linkID,
		PayloadLen: plen,
		Padding:    b[HeaderSize:],
	}, nil
}

// NewProbeID returns a cryptographically random 128-bit probe id.
func NewProbeID() ([16]byte, error) {
	var id [16]byte
	_, err := rand.Read(id[:])
	return id, err
}

// RespondOuter builds a response outer packet for a request.
func RespondOuter(self, peer netip.Addr, req *Probe) ([]byte, error) {
	return BuildOuter(self, peer, KindResp, req.ProbeID, req.LinkID, int(req.PayloadLen))
}
