package ipip_test

import (
	"net/netip"
	"testing"

	"anylink/internal/dataplane/ipip"
	"anylink/internal/dataplane/packet"
)

func TestEncapDecap(t *testing.T) {
	inner := make([]byte, 40)
	inner[0] = 0x45
	inner[2], inner[3] = 0, 40
	inner[8] = 64
	inner[9] = 1
	copy(inner[12:16], []byte{198, 18, 0, 1})
	copy(inner[16:20], []byte{198, 18, 0, 2})
	sum := packet.HeaderChecksum(inner[:20])
	inner[10] = byte(sum >> 8)
	inner[11] = byte(sum)

	self := netip.MustParseAddr("198.19.0.1")
	nh := netip.MustParseAddr("198.19.0.2")
	outer, err := ipip.Encapsulate(self, nh, inner)
	if err != nil {
		t.Fatal(err)
	}
	op, err := packet.ParseIPv4(outer)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ipip.Decapsulate(op)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(inner) {
		t.Fatalf("%d vs %d", len(got), len(inner))
	}
}
