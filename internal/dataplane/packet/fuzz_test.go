package packet_test

import (
	"testing"

	"anylink/internal/dataplane/packet"
)

func FuzzParseIPv4(f *testing.F) {
	f.Add(buildIPv4(64, 4, [4]byte{198, 19, 0, 1}, [4]byte{198, 19, 0, 2}, []byte("abcd"), 0))
	f.Add(buildIPv4(1, 1, [4]byte{1, 2, 3, 4}, [4]byte{5, 6, 7, 8}, nil, 0x4000))
	f.Add([]byte{0x45})
	f.Add([]byte{0x60, 0, 0, 0}) // v6-ish
	f.Fuzz(func(t *testing.T, data []byte) {
		p, err := packet.ParseIPv4(data)
		if err != nil {
			code := packet.CodeOf(err)
			switch code {
			case packet.CodePacketTooShort,
				packet.CodeInvalidIPv4Version,
				packet.CodeInvalidIHL,
				packet.CodeInvalidTotalLength,
				packet.CodeInvalidChecksum,
				packet.CodeUnsupportedFragment:
				return
			default:
				t.Fatalf("unexpected error code %q", code)
			}
		}
		if p.HeaderLen < 20 || p.TotalLen < p.HeaderLen || p.TotalLen != len(p.Raw) {
			t.Fatalf("inconsistent packet: %+v", p)
		}
		if len(p.Payload) != p.TotalLen-p.HeaderLen {
			t.Fatalf("payload length mismatch")
		}
	})
}
