package linkprobe_test

import (
	"net/netip"
	"testing"

	"anylink/internal/dataplane/linkprobe"
	"anylink/internal/dataplane/packet"
)

func TestBuildParseRoundTrip(t *testing.T) {
	self := netip.MustParseAddr("198.19.0.1")
	peer := netip.MustParseAddr("198.19.0.2")
	id, err := linkprobe.NewProbeID()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := linkprobe.BuildOuter(self, peer, linkprobe.KindReq, id, 42, 64)
	if err != nil {
		t.Fatal(err)
	}
	pkt, err := packet.ParseIPv4(raw)
	if err != nil {
		t.Fatal(err)
	}
	if pkt.Protocol != packet.ProtoProbe || pkt.TTL != 1 || !pkt.DF {
		t.Fatalf("header %+v", pkt)
	}
	if pkt.Src != self || pkt.Dst != peer {
		t.Fatal("addrs")
	}
	p, err := linkprobe.ParsePayload(pkt.Payload)
	if err != nil {
		t.Fatal(err)
	}
	if p.Kind != linkprobe.KindReq || p.LinkID != 42 || p.ProbeID != id || p.PayloadLen != 64 {
		t.Fatalf("%+v", p)
	}
	resp, err := linkprobe.RespondOuter(peer, self, p)
	if err != nil {
		t.Fatal(err)
	}
	rp, err := packet.ParseIPv4(resp)
	if err != nil {
		t.Fatal(err)
	}
	pr, err := linkprobe.ParsePayload(rp.Payload)
	if err != nil || pr.Kind != linkprobe.KindResp || pr.ProbeID != id {
		t.Fatalf("%+v %v", pr, err)
	}
}

func TestRejectBadMagic(t *testing.T) {
	buf := make([]byte, linkprobe.HeaderSize)
	copy(buf, []byte("BADMAGIC"))
	_, err := linkprobe.ParsePayload(buf)
	if err != linkprobe.ErrBadMagic {
		t.Fatalf("%v", err)
	}
}
