package overlaytun_test

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"anylink/internal/dataplane/forwarder"
	"anylink/internal/dataplane/ipip"
	"anylink/internal/dataplane/memtun"
	"anylink/internal/dataplane/overlaytun"
	"anylink/internal/dataplane/packet"
)

func TestBridgeHostToWG(t *testing.T) {
	selfO := netip.MustParseAddr("198.18.0.1")
	selfT := netip.MustParseAddr("198.19.0.1")
	peerO := netip.MustParseAddr("198.18.0.2")
	peerT := netip.MustParseAddr("198.19.0.2")
	cidr := netip.MustParsePrefix("198.18.0.0/16")

	mem := memtun.New(memtun.Config{Name: "t"})
	t.Cleanup(func() { _ = mem.Close() })
	fwd := forwarder.New(forwarder.Config{
		SelfOverlay: selfO, SelfTransport: selfT, OverlayCIDR: cidr, OverlayMTU: 1280,
		Peers: map[netip.Addr]struct{}{peerT: {}},
		FIB:   map[netip.Addr]forwarder.NextHop{peerO: {ViaTransport: peerT, LinkID: 1}},
	})
	ov := overlaytun.NewMemoryOverlay("test0")
	ctx, cancel := context.WithCancel(context.Background())
	stop, st := overlaytun.StartBridge(ctx, ov, mem, fwd)
	t.Cleanup(func() { cancel(); stop() })
	if !st.Running {
		t.Fatal(st)
	}

	inner := mustInner(selfO, peerO, []byte("hello-bridge"))
	if !ov.InjectHost(inner) {
		t.Fatal("inject")
	}

	deadline := time.After(2 * time.Second)
	for {
		select {
		case <-deadline:
			t.Fatal("no packet toward WG")
		default:
			if pkt, ok := mem.ToWGQueue().TryDequeue(); ok {
				outer, err := packet.ParseIPv4(pkt)
				if err != nil {
					t.Fatal(err)
				}
				if outer.Dst != peerT || outer.Protocol != packet.ProtoIPinIP {
					t.Fatalf("%+v", outer)
				}
				dec, err := ipip.Decapsulate(outer)
				if err != nil {
					t.Fatal(err)
				}
				in, err := packet.ParseIPv4(dec)
				if err != nil || string(in.Payload) != "hello-bridge" {
					t.Fatalf("%v %v", in, err)
				}
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
}

func mustInner(src, dst netip.Addr, payload []byte) []byte {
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
