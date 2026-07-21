package packet_test

import (
	"encoding/binary"
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"anylink/internal/dataplane/packet"
)

func buildIPv4(ttl, proto uint8, src, dst [4]byte, payload []byte, frag uint16) []byte {
	ihl := 5
	total := ihl*4 + len(payload)
	b := make([]byte, total)
	b[0] = 0x45
	b[1] = 0
	binary.BigEndian.PutUint16(b[2:4], uint16(total))
	binary.BigEndian.PutUint16(b[4:6], 0x1234) // id
	binary.BigEndian.PutUint16(b[6:8], frag)
	b[8] = ttl
	b[9] = proto
	copy(b[12:16], src[:])
	copy(b[16:20], dst[:])
	copy(b[20:], payload)
	binary.BigEndian.PutUint16(b[10:12], 0)
	sum := packet.HeaderChecksum(b[:20])
	binary.BigEndian.PutUint16(b[10:12], sum)
	return b
}

func TestParseOK(t *testing.T) {
	b := buildIPv4(64, packet.ProtoIPinIP, [4]byte{198, 19, 0, 1}, [4]byte{198, 19, 0, 2}, []byte{1, 2, 3, 4}, 0x4000)
	p, err := packet.ParseIPv4(b)
	if err != nil {
		t.Fatal(err)
	}
	if p.TTL != 64 || p.Protocol != packet.ProtoIPinIP || !p.DF {
		t.Fatalf("fields: %+v", p)
	}
	if p.Src.String() != "198.19.0.1" || p.Dst.String() != "198.19.0.2" {
		t.Fatalf("addrs %s %s", p.Src, p.Dst)
	}
	if len(p.Payload) != 4 {
		t.Fatalf("payload len %d", len(p.Payload))
	}
}

func TestRejectFragment(t *testing.T) {
	cases := []struct {
		name string
		frag uint16
	}{
		{"mf", 0x2000},
		{"offset", 0x0001},
		{"mf+offset", 0x2001},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := buildIPv4(64, 4, [4]byte{1, 1, 1, 1}, [4]byte{2, 2, 2, 2}, []byte{0}, tc.frag)
			_, err := packet.ParseIPv4(b)
			if packet.CodeOf(err) != packet.CodeUnsupportedFragment {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestMalformedCorpus(t *testing.T) {
	dir := filepath.Join("testdata", "corpus")
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"too_short.bin":           packet.CodePacketTooShort,
		"bad_version.bin":         packet.CodeInvalidIPv4Version,
		"bad_ihl.bin":             packet.CodeInvalidIHL,
		"bad_total_length.bin":    packet.CodeInvalidTotalLength,
		"bad_checksum.bin":        packet.CodeInvalidChecksum,
		"fragment_mf.bin":         packet.CodeUnsupportedFragment,
		"fragment_offset.bin":     packet.CodeUnsupportedFragment,
	}
	for _, ent := range ents {
		if ent.IsDir() {
			continue
		}
		code, ok := want[ent.Name()]
		if !ok {
			t.Fatalf("unexpected corpus file %s", ent.Name())
		}
		raw, err := os.ReadFile(filepath.Join(dir, ent.Name()))
		if err != nil {
			t.Fatal(err)
		}
		_, err = packet.ParseIPv4(raw)
		if packet.CodeOf(err) != code {
			t.Fatalf("%s: got %v want %s", ent.Name(), err, code)
		}
	}
}

func TestOverlayValidation(t *testing.T) {
	cidr := netip.MustParsePrefix("198.18.0.0/16")
	src := netip.MustParseAddr("198.18.0.1")
	dst := netip.MustParseAddr("198.18.0.2")
	if err := packet.ValidateOverlayAddresses(src, dst, cidr); err != nil {
		t.Fatal(err)
	}
	if err := packet.ValidateOverlayAddresses(netip.MustParseAddr("10.0.0.1"), dst, cidr); packet.CodeOf(err) != packet.CodeInvalidOverlaySource {
		t.Fatalf("got %v", err)
	}
	if err := packet.ValidateOverlayAddresses(src, netip.MustParseAddr("8.8.8.8"), cidr); packet.CodeOf(err) != packet.CodeInvalidOverlayDestination {
		t.Fatalf("got %v", err)
	}
	if err := packet.ValidateHostSource(src, src); err != nil {
		t.Fatal(err)
	}
	if err := packet.ValidateHostSource(dst, src); packet.CodeOf(err) != packet.CodeInvalidOverlaySource {
		t.Fatalf("got %v", err)
	}
}

func TestRequireProtocol(t *testing.T) {
	b := buildIPv4(64, packet.ProtoICMP, [4]byte{1, 1, 1, 1}, [4]byte{2, 2, 2, 2}, nil, 0)
	p, err := packet.ParseIPv4(b)
	if err != nil {
		t.Fatal(err)
	}
	if err := packet.RequireProtocol(p, packet.ProtoIPinIP); packet.CodeOf(err) != packet.CodeUnsupportedProtocol {
		t.Fatalf("got %v", err)
	}
}

func TestDecrementTTL(t *testing.T) {
	b := buildIPv4(2, 4, [4]byte{1, 1, 1, 1}, [4]byte{2, 2, 2, 2}, []byte{9}, 0)
	p, err := packet.ParseIPv4(append([]byte(nil), b...))
	if err != nil {
		t.Fatal(err)
	}
	ok, err := packet.DecrementTTL(p)
	if err != nil || !ok || p.TTL != 1 {
		t.Fatalf("ok=%v err=%v ttl=%d", ok, err, p.TTL)
	}
	if _, err := packet.ParseIPv4(p.Raw); err != nil {
		t.Fatalf("checksum after ttl: %v", err)
	}
	ok, err = packet.DecrementTTL(p)
	if err != nil || ok {
		t.Fatalf("expected drop at ttl=1, ok=%v err=%v", ok, err)
	}
}
