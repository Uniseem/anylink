package icmp_test

import (
	"net/netip"
	"testing"

	"anylink/internal/dataplane/icmp"
	"anylink/internal/dataplane/packet"
)

func mustParse(t *testing.T, b []byte) *packet.IPv4Packet {
	t.Helper()
	p, err := packet.ParseIPv4(b)
	if err != nil {
		t.Fatal(err)
	}
	// Work on a mutable copy for TTL tests etc.
	cp := append([]byte(nil), p.Raw...)
	out, err := packet.ParseIPv4(cp)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func sampleInner(t *testing.T) *packet.IPv4Packet {
	t.Helper()
	b := makeIPv4(64, packet.ProtoIPinIP, [4]byte{198, 18, 0, 7}, [4]byte{198, 18, 0, 9}, []byte{0xaa, 0xbb, 0xcc, 0xdd, 1, 2, 3, 4, 5})
	return mustParse(t, b)
}

func makeIPv4(ttl, proto uint8, src, dst [4]byte, payload []byte) []byte {
	total := 20 + len(payload)
	b := make([]byte, total)
	b[0] = 0x45
	b[2] = byte(total >> 8)
	b[3] = byte(total)
	b[8] = ttl
	b[9] = proto
	copy(b[12:16], src[:])
	copy(b[16:20], dst[:])
	copy(b[20:], payload)
	b[10], b[11] = 0, 0
	sum := packet.HeaderChecksum(b[:20])
	b[10] = byte(sum >> 8)
	b[11] = byte(sum)
	return b
}

func TestThreeICMPTypes(t *testing.T) {
	self := netip.MustParseAddr("198.18.0.1")
	orig := sampleInner(t)
	p := icmp.BuildParams{SelfOverlay: self, Original: orig, Limiter: icmp.AllowAll{}}

	hu, ok := icmp.HostUnreachable(p)
	if !ok || hu.Type != icmp.TypeDestUnreach || hu.Code != icmp.CodeHostUnreach {
		t.Fatalf("host unreachable: %+v ok=%v", hu, ok)
	}
	fn, ok := icmp.FragmentationNeeded(p, 1280)
	if !ok || fn.Type != 3 || fn.Code != 4 || fn.NextHopMTU != 1280 {
		t.Fatalf("frag needed: %+v ok=%v", fn, ok)
	}
	te, ok := icmp.TimeExceeded(p)
	if !ok || te.Type != icmp.TypeTimeExceeded || te.Code != icmp.CodeTTLExceeded {
		t.Fatalf("time exceeded: %+v ok=%v", te, ok)
	}

	for _, msg := range []*icmp.Message{hu, fn, te} {
		parsed, err := packet.ParseIPv4(msg.Raw)
		if err != nil {
			t.Fatal(err)
		}
		if parsed.Src != self || parsed.Dst != orig.Src {
			t.Fatalf("addrs got %s->%s", parsed.Src, parsed.Dst)
		}
		if parsed.Protocol != packet.ProtoICMP {
			t.Fatal("not icmp")
		}
		if len(parsed.Payload) < 8+20 {
			t.Fatalf("quoted too short: %d", len(parsed.Payload))
		}
		// Quoted original starts after ICMP header.
		quoted := parsed.Payload[8:]
		if quoted[0]>>4 != 4 {
			t.Fatal("quoted not ipv4")
		}
	}
}

func TestNoRecursiveICMP(t *testing.T) {
	self := netip.MustParseAddr("198.18.0.1")
	// Build a valid HostUnreachable, then treat it as the "original" that fails.
	inner := sampleInner(t)
	first, ok := icmp.HostUnreachable(icmp.BuildParams{SelfOverlay: self, Original: inner})
	if !ok {
		t.Fatal("expected first icmp")
	}
	icmpPkt, err := packet.ParseIPv4(first.Raw)
	if err != nil {
		t.Fatal(err)
	}
	// Attempting to generate ICMP against an ICMP error must be suppressed.
	if _, ok := icmp.HostUnreachable(icmp.BuildParams{SelfOverlay: self, Original: icmpPkt}); ok {
		t.Fatal("must not recurse on ICMP error")
	}
	if _, ok := icmp.TimeExceeded(icmp.BuildParams{SelfOverlay: self, Original: icmpPkt}); ok {
		t.Fatal("must not recurse time exceeded")
	}
	if _, ok := icmp.FragmentationNeeded(icmp.BuildParams{SelfOverlay: self, Original: icmpPkt}, 1280); ok {
		t.Fatal("must not recurse frag needed")
	}
}

func TestSuppressBroadcastMulticastInvalidSource(t *testing.T) {
	self := netip.MustParseAddr("198.18.0.1")
	cases := []struct {
		name string
		src  [4]byte
		dst  [4]byte
	}{
		{"unspecified_src", [4]byte{0, 0, 0, 0}, [4]byte{198, 18, 0, 2}},
		{"multicast_src", [4]byte{224, 0, 0, 1}, [4]byte{198, 18, 0, 2}},
		{"multicast_dst", [4]byte{198, 18, 0, 7}, [4]byte{224, 0, 0, 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := makeIPv4(64, 4, tc.src, tc.dst, []byte{1, 2, 3, 4, 5, 6, 7, 8})
			orig := mustParse(t, b)
			if _, ok := icmp.HostUnreachable(icmp.BuildParams{SelfOverlay: self, Original: orig}); ok {
				t.Fatal("expected suppression")
			}
		})
	}
}

type denyAll struct{}

func (denyAll) Allow(string, netip.Addr) bool { return false }

func TestLimiter(t *testing.T) {
	self := netip.MustParseAddr("198.18.0.1")
	orig := sampleInner(t)
	if _, ok := icmp.HostUnreachable(icmp.BuildParams{SelfOverlay: self, Original: orig, Limiter: denyAll{}}); ok {
		t.Fatal("limiter should deny")
	}
}
