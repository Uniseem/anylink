package forwarder_test

import (
	"net/netip"
	"testing"

	"anylink/internal/dataplane/forwarder"
	"anylink/internal/dataplane/ipip"
	"anylink/internal/dataplane/linkprobe"
	"anylink/internal/dataplane/packet"
)

func TestThreeHopForwardAndProbe(t *testing.T) {
	overlay := netip.MustParsePrefix("198.18.0.0/16")
	aOverlay := netip.MustParseAddr("198.18.0.1")
	bOverlay := netip.MustParseAddr("198.18.0.2")
	aTransport := netip.MustParseAddr("198.19.0.1")
	bTransport := netip.MustParseAddr("198.19.0.2")

	fwd := forwarder.New(forwarder.Config{
		SelfOverlay:   aOverlay,
		SelfTransport: aTransport,
		OverlayCIDR:   overlay,
		OverlayMTU:    1280,
		Peers:         map[netip.Addr]struct{}{bTransport: {}},
		FIB: map[netip.Addr]forwarder.NextHop{
			bOverlay: {ViaTransport: bTransport, LinkID: 1},
		},
	})

	// Host packet A -> B
	inner := mustInner(t, aOverlay, bOverlay, []byte{1, 2, 3, 4, 5, 6, 7, 8})
	toWG, _ := fwd.HandleHostPacket(inner)
	if len(toWG) != 1 {
		t.Fatalf("expected encap, got %d", len(toWG))
	}
	op, err := packet.ParseIPv4(toWG[0])
	if err != nil || op.Protocol != packet.ProtoIPinIP {
		t.Fatalf("%v %+v", err, op)
	}

	// B receives outer and delivers local
	bfwd := forwarder.New(forwarder.Config{
		SelfOverlay:   bOverlay,
		SelfTransport: bTransport,
		OverlayCIDR:   overlay,
		Peers:         map[netip.Addr]struct{}{aTransport: {}},
	})
	_, local := bfwd.HandleWGPlaintext(toWG[0])
	if local == nil {
		t.Fatal("expected local delivery")
	}

	// LinkProbe request
	id, _ := linkprobe.NewProbeID()
	req, err := linkprobe.BuildOuter(aTransport, bTransport, linkprobe.KindReq, id, 7, 32)
	if err != nil {
		t.Fatal(err)
	}
	resp, _ := bfwd.HandleWGPlaintext(req)
	if len(resp) != 1 {
		t.Fatalf("probe resp %d", len(resp))
	}
	if bfwd.C.ProbeHandled.Load() != 1 {
		t.Fatal("probe counter")
	}
}

func TestSecondaryLinkNoFIBStaysIdle(t *testing.T) {
	// Peer exists but FIB empty => host packet gets ICMP host unreachable, not forward.
	overlay := netip.MustParsePrefix("198.18.0.0/16")
	selfO := netip.MustParseAddr("198.18.0.1")
	dstO := netip.MustParseAddr("198.18.0.9")
	selfT := netip.MustParseAddr("198.19.0.1")
	peerT := netip.MustParseAddr("198.19.0.9")
	fwd := forwarder.New(forwarder.Config{
		SelfOverlay:   selfO,
		SelfTransport: selfT,
		OverlayCIDR:   overlay,
		Peers:         map[netip.Addr]struct{}{peerT: {}},
		FIB:           map[netip.Addr]forwarder.NextHop{},
	})
	inner := mustInner(t, selfO, dstO, []byte{0, 1, 2, 3, 4, 5, 6, 7})
	toWG, icmpOut := fwd.HandleHostPacket(inner)
	if len(toWG) != 0 {
		t.Fatal("must not forward without FIB")
	}
	if len(icmpOut) != 1 {
		t.Fatal("expected ICMP")
	}
	if fwd.C.Forwarded.Load() != 0 {
		t.Fatal("forwarded")
	}
}

func mustInner(t *testing.T, src, dst netip.Addr, payload []byte) []byte {
	t.Helper()
	total := 20 + len(payload)
	b := make([]byte, total)
	b[0] = 0x45
	b[2] = byte(total >> 8)
	b[3] = byte(total)
	b[8] = 64
	b[9] = 1
	s, d := src.As4(), dst.As4()
	copy(b[12:16], s[:])
	copy(b[16:20], d[:])
	copy(b[20:], payload)
	sum := packet.HeaderChecksum(b[:20])
	b[10] = byte(sum >> 8)
	b[11] = byte(sum)
	return b
}

func TestIPIPHelpersUsed(t *testing.T) {
	_, _ = ipip.Encapsulate(netip.MustParseAddr("198.19.0.1"), netip.MustParseAddr("198.19.0.2"), mustInner(t, netip.MustParseAddr("198.18.0.1"), netip.MustParseAddr("198.18.0.2"), []byte{1, 2, 3, 4, 5, 6, 7, 8}))
}
