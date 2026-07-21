// Package frame encodes/decodes control-plane frames (§8.4 / §32 / T07).
package frame

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const MaxFrameSize = 1 << 20 // 1 MiB hard limit (§8.4)

type Type byte

const (
	TypeHello          Type = 1
	TypePing           Type = 2
	TypePong           Type = 3
	TypeDownEnvelope   Type = 4
	TypeUpEnvelope     Type = 5
	TypeUpAck          Type = 6
	TypeUpNack         Type = 7
	TypeProtocolError  Type = 8
)

var (
	ErrTooLarge     = errors.New("frame: exceeds 1MiB limit")
	ErrZeroLength   = errors.New("frame: length 0 illegal")
	ErrUnknownType  = errors.New("frame: unknown type")
	ErrTruncated    = errors.New("frame: truncated")
	ErrShortBuffer  = errors.New("frame: short buffer")
)

// Frame is type byte + JSON body (canonical at rest for signed envelopes).
type Frame struct {
	Type Type
	Body []byte
}

func (t Type) Valid() bool {
	return t >= TypeHello && t <= TypeProtocolError
}

// Encode returns length-prefixed wire bytes: u32be(len) || type || body.
func Encode(f Frame) ([]byte, error) {
	if !f.Type.Valid() {
		return nil, ErrUnknownType
	}
	payloadLen := 1 + len(f.Body)
	if payloadLen == 0 {
		return nil, ErrZeroLength
	}
	if payloadLen > MaxFrameSize {
		return nil, ErrTooLarge
	}
	out := make([]byte, 4+payloadLen)
	binary.BigEndian.PutUint32(out[:4], uint32(payloadLen))
	out[4] = byte(f.Type)
	copy(out[5:], f.Body)
	return out, nil
}

// Decode parses one complete frame from b (must include length prefix).
func Decode(b []byte) (Frame, int, error) {
	if len(b) < 4 {
		return Frame{}, 0, ErrTruncated
	}
	n := int(binary.BigEndian.Uint32(b[:4]))
	if n == 0 {
		return Frame{}, 0, ErrZeroLength
	}
	if n > MaxFrameSize {
		return Frame{}, 0, ErrTooLarge
	}
	if len(b) < 4+n {
		return Frame{}, 0, ErrTruncated
	}
	payload := b[4 : 4+n]
	t := Type(payload[0])
	if !t.Valid() {
		return Frame{}, 0, ErrUnknownType
	}
	body := append([]byte(nil), payload[1:]...)
	return Frame{Type: t, Body: body}, 4 + n, nil
}

// Read reads exactly one frame from r.
func Read(r io.Reader) (Frame, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return Frame{}, err
	}
	n := int(binary.BigEndian.Uint32(hdr[:]))
	if n == 0 {
		return Frame{}, ErrZeroLength
	}
	if n > MaxFrameSize {
		return Frame{}, ErrTooLarge
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return Frame{}, err
	}
	t := Type(buf[0])
	if !t.Valid() {
		return Frame{}, ErrUnknownType
	}
	return Frame{Type: t, Body: append([]byte(nil), buf[1:]...)}, nil
}

// Write encodes and writes one frame.
func Write(w io.Writer, f Frame) error {
	raw, err := Encode(f)
	if err != nil {
		return err
	}
	_, err = w.Write(raw)
	return err
}

func (t Type) String() string {
	switch t {
	case TypeHello:
		return "HELLO"
	case TypePing:
		return "PING"
	case TypePong:
		return "PONG"
	case TypeDownEnvelope:
		return "DOWN_ENVELOPE"
	case TypeUpEnvelope:
		return "UP_ENVELOPE"
	case TypeUpAck:
		return "UP_ACK"
	case TypeUpNack:
		return "UP_NACK"
	case TypeProtocolError:
		return "PROTOCOL_ERROR"
	default:
		return fmt.Sprintf("UNKNOWN(%d)", t)
	}
}
