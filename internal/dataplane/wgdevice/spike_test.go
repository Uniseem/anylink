package wgdevice_test

import (
	"bytes"
	"fmt"
	"net/netip"
	"sync"
	"testing"
	"time"

	"anylink/internal/dataplane/forwarder"
	"anylink/internal/dataplane/linkprobe"
	"anylink/internal/dataplane/memtun"
	"anylink/internal/dataplane/packet"
	"anylink/internal/dataplane/wgdevice"
	"golang.zx2c4.com/wireguard/conn"
)

type spikeNode struct {
	name      string
	keys      wgdevice.KeyPair
	transport netip.Addr
	overlay   netip.Addr
	tun       *memtun.MemTUN
	eng       *wgdevice.Engine
	fwd       *forwarder.Forwarder
	local     chan []byte
	stop      chan struct{}
	wg        sync.WaitGroup
}

func newSpikeNode(t *testing.T, name string, transport, overlay netip.Addr, peers map[netip.Addr]struct{}, fib map[netip.Addr]forwarder.NextHop) *spikeNode {
	t.Helper()
	keys, err := wgdevice.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	tun := memtun.New(memtun.Config{Name: name, MTU: 1300})
	eng := wgdevice.Open(tun, conn.NewDefaultBind(), name+": ")
	fwd := forwarder.New(forwarder.Config{
		SelfOverlay:   overlay,
		SelfTransport: transport,
		OverlayCIDR:   netip.MustParsePrefix("198.18.0.0/16"),
		OverlayMTU:    1280,
		Peers:         peers,
		FIB:           fib,
	})
	n := &spikeNode{
		name:      name,
		keys:      keys,
		transport: transport,
		overlay:   overlay,
		tun:       tun,
		eng:       eng,
		fwd:       fwd,
		local:     make(chan []byte, 64),
		stop:      make(chan struct{}),
	}
	n.wg.Add(1)
	go n.loop()
	t.Cleanup(func() {
		close(n.stop)
		n.eng.Close()
		n.wg.Wait()
	})
	return n
}

func (n *spikeNode) loop() {
	defer n.wg.Done()
	buf := make([]byte, 65535)
	for {
		select {
		case <-n.stop:
			return
		default:
		}
		// Non-blocking poll with short sleep so Close can progress.
		pkt, ok := n.tun.FromWGQueue().TryDequeue()
		if !ok {
			select {
			case <-n.stop:
				return
			case <-time.After(2 * time.Millisecond):
			}
			continue
		}
		if len(pkt) > len(buf) {
			continue
		}
		copy(buf, pkt)
		toWG, local := n.fwd.HandleWGPlaintext(buf[:len(pkt)])
		for _, p := range toWG {
			_ = n.tun.InjectOutbound(p)
		}
		if local != nil {
			select {
			case n.local <- append([]byte(nil), local...):
			default:
			}
		}
	}
}

func (n *spikeNode) applyPeers(t *testing.T, peers []wgdevice.PeerSpec) {
	t.Helper()
	spec := wgdevice.DeviceSpec{
		PrivateKey: n.keys.PrivateHex,
		ListenPort: 0,
		Peers:      peers,
	}
	if err := n.eng.Apply(spec); err != nil {
		t.Fatalf("%s apply: %v", n.name, err)
	}
}

func (n *spikeNode) sendHost(dst netip.Addr, payload []byte) {
	inner := mustIPv4(n.overlay, dst, payload)
	toWG, _ := n.fwd.HandleHostPacket(inner)
	for _, p := range toWG {
		_ = n.tun.InjectOutbound(p)
	}
}

func (n *spikeNode) sendProbe(peer netip.Addr, linkID uint64) error {
	id, err := linkprobe.NewProbeID()
	if err != nil {
		return err
	}
	req, err := linkprobe.BuildOuter(n.transport, peer, linkprobe.KindReq, id, linkID, 16)
	if err != nil {
		return err
	}
	if !n.tun.InjectOutbound(req) {
		return fmt.Errorf("inject probe failed")
	}
	return nil
}

func mustIPv4(src, dst netip.Addr, payload []byte) []byte {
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

func waitLocal(t *testing.T, n *spikeNode, wantPayload []byte, timeout time.Duration) {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case got := <-n.local:
			p, err := packet.ParseIPv4(got)
			if err != nil {
				continue
			}
			if bytes.Equal(p.Payload, wantPayload) {
				return
			}
		case <-deadline:
			t.Fatalf("%s: timed out waiting for payload %v", n.name, wantPayload)
		}
	}
}

func TestSingleDeviceMultiPeerIPIP(t *testing.T) {
	// Hub B with peers A and C — single Device, multi Peer, Transport AllowedIPs.
	aT := netip.MustParseAddr("198.19.0.1")
	bT := netip.MustParseAddr("198.19.0.2")
	cT := netip.MustParseAddr("198.19.0.3")
	aO := netip.MustParseAddr("198.18.0.1")
	bO := netip.MustParseAddr("198.18.0.2")
	cO := netip.MustParseAddr("198.18.0.3")

	a := newSpikeNode(t, "A", aT, aO,
		map[netip.Addr]struct{}{bT: {}},
		map[netip.Addr]forwarder.NextHop{
			cO: {ViaTransport: bT, LinkID: 1},
			bO: {ViaTransport: bT, LinkID: 1},
		})
	b := newSpikeNode(t, "B", bT, bO,
		map[netip.Addr]struct{}{aT: {}, cT: {}},
		map[netip.Addr]forwarder.NextHop{
			aO: {ViaTransport: aT, LinkID: 1},
			cO: {ViaTransport: cT, LinkID: 2},
		})
	c := newSpikeNode(t, "C", cT, cO,
		map[netip.Addr]struct{}{bT: {}},
		map[netip.Addr]forwarder.NextHop{
			aO: {ViaTransport: bT, LinkID: 2},
			bO: {ViaTransport: bT, LinkID: 2},
		})

	a.applyPeers(t, []wgdevice.PeerSpec{{
		PublicKey: b.keys.PublicHex, AllowedIP: bT.String() + "/32", PersistentKeepaliveSecs: 25,
	}})
	b.applyPeers(t, []wgdevice.PeerSpec{
		{PublicKey: a.keys.PublicHex, AllowedIP: aT.String() + "/32"},
		{PublicKey: c.keys.PublicHex, AllowedIP: cT.String() + "/32"},
	})
	c.applyPeers(t, []wgdevice.PeerSpec{{
		PublicKey: b.keys.PublicHex, AllowedIP: bT.String() + "/32", PersistentKeepaliveSecs: 25,
	}})

	aEP := fmt.Sprintf("127.0.0.1:%d", a.eng.ListenPort())
	bEP := fmt.Sprintf("127.0.0.1:%d", b.eng.ListenPort())
	cEP := fmt.Sprintf("127.0.0.1:%d", c.eng.ListenPort())
	if err := a.eng.SetPeerEndpoint(b.keys.PublicHex, bEP); err != nil {
		t.Fatal(err)
	}
	if err := b.eng.SetPeerEndpoint(a.keys.PublicHex, aEP); err != nil {
		t.Fatal(err)
	}
	if err := b.eng.SetPeerEndpoint(c.keys.PublicHex, cEP); err != nil {
		t.Fatal(err)
	}
	if err := c.eng.SetPeerEndpoint(b.keys.PublicHex, bEP); err != nil {
		t.Fatal(err)
	}

	payload := []byte("three-hop-m0")
	a.sendHost(cO, payload)
	waitLocal(t, c, payload, 8*time.Second)

	if b.fwd.C.Forwarded.Load() == 0 {
		t.Fatal("hub B must forward transit")
	}
	if a.fwd.C.Forwarded.Load() == 0 {
		t.Fatal("A must encap")
	}
}

func TestSecondaryLinkNoFIBOnlyProbe(t *testing.T) {
	// Peer D exists (WG + AllowedIPs) but FIB has no entry via D.
	// Host traffic must not produce IP-in-IP toward D; LinkProbe still works.
	aT := netip.MustParseAddr("198.19.0.11")
	dT := netip.MustParseAddr("198.19.0.19")
	aO := netip.MustParseAddr("198.18.0.11")
	dO := netip.MustParseAddr("198.18.0.19")

	a := newSpikeNode(t, "A", aT, aO,
		map[netip.Addr]struct{}{dT: {}},
		map[netip.Addr]forwarder.NextHop{}) // empty FIB
	d := newSpikeNode(t, "D", dT, dO,
		map[netip.Addr]struct{}{aT: {}},
		map[netip.Addr]forwarder.NextHop{})

	a.applyPeers(t, []wgdevice.PeerSpec{{
		PublicKey: d.keys.PublicHex, AllowedIP: dT.String() + "/32", PersistentKeepaliveSecs: 25,
	}})
	d.applyPeers(t, []wgdevice.PeerSpec{{
		PublicKey: a.keys.PublicHex, AllowedIP: aT.String() + "/32",
	}})
	aEP := fmt.Sprintf("127.0.0.1:%d", a.eng.ListenPort())
	dEP := fmt.Sprintf("127.0.0.1:%d", d.eng.ListenPort())
	_ = a.eng.SetPeerEndpoint(d.keys.PublicHex, dEP)
	_ = d.eng.SetPeerEndpoint(a.keys.PublicHex, aEP)

	before := a.fwd.C.Forwarded.Load()
	a.sendHost(dO, []byte("should-not-forward"))
	time.Sleep(200 * time.Millisecond)
	if a.fwd.C.Forwarded.Load() != before {
		t.Fatal("must not forward without FIB")
	}
	if a.fwd.C.DropNoRoute.Load() == 0 {
		t.Fatal("expected no-route")
	}

	if err := a.sendProbe(dT, 99); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(5 * time.Second)
	for {
		if d.fwd.C.ProbeHandled.Load() > 0 {
			break
		}
		select {
		case <-deadline:
			t.Fatal("probe not handled on secondary idle peer")
		case <-time.After(20 * time.Millisecond):
		}
	}
	if a.fwd.C.Forwarded.Load() != before {
		t.Fatal("probe must not increment IP-in-IP forward counter")
	}
}

func TestAsymmetricPath(t *testing.T) {
	// A--B--C and A--D--C; forward A→C via B, return C→A via D.
	aT := netip.MustParseAddr("198.19.0.21")
	bT := netip.MustParseAddr("198.19.0.22")
	cT := netip.MustParseAddr("198.19.0.23")
	dT := netip.MustParseAddr("198.19.0.24")
	aO := netip.MustParseAddr("198.18.0.21")
	bO := netip.MustParseAddr("198.18.0.22")
	cO := netip.MustParseAddr("198.18.0.23")
	dO := netip.MustParseAddr("198.18.0.24")

	a := newSpikeNode(t, "A", aT, aO,
		map[netip.Addr]struct{}{bT: {}, dT: {}},
		map[netip.Addr]forwarder.NextHop{
			cO: {ViaTransport: bT, LinkID: 1},
			bO: {ViaTransport: bT, LinkID: 1},
			dO: {ViaTransport: dT, LinkID: 2},
		})
	b := newSpikeNode(t, "B", bT, bO,
		map[netip.Addr]struct{}{aT: {}, cT: {}},
		map[netip.Addr]forwarder.NextHop{
			aO: {ViaTransport: aT, LinkID: 1},
			cO: {ViaTransport: cT, LinkID: 1},
		})
	c := newSpikeNode(t, "C", cT, cO,
		map[netip.Addr]struct{}{bT: {}, dT: {}},
		map[netip.Addr]forwarder.NextHop{
			aO: {ViaTransport: dT, LinkID: 2}, // return via D
			bO: {ViaTransport: bT, LinkID: 1},
			dO: {ViaTransport: dT, LinkID: 2},
		})
	d := newSpikeNode(t, "D", dT, dO,
		map[netip.Addr]struct{}{aT: {}, cT: {}},
		map[netip.Addr]forwarder.NextHop{
			aO: {ViaTransport: aT, LinkID: 2},
			cO: {ViaTransport: cT, LinkID: 2},
		})

	a.applyPeers(t, []wgdevice.PeerSpec{
		{PublicKey: b.keys.PublicHex, AllowedIP: bT.String() + "/32", PersistentKeepaliveSecs: 25},
		{PublicKey: d.keys.PublicHex, AllowedIP: dT.String() + "/32", PersistentKeepaliveSecs: 25},
	})
	b.applyPeers(t, []wgdevice.PeerSpec{
		{PublicKey: a.keys.PublicHex, AllowedIP: aT.String() + "/32"},
		{PublicKey: c.keys.PublicHex, AllowedIP: cT.String() + "/32"},
	})
	c.applyPeers(t, []wgdevice.PeerSpec{
		{PublicKey: b.keys.PublicHex, AllowedIP: bT.String() + "/32", PersistentKeepaliveSecs: 25},
		{PublicKey: d.keys.PublicHex, AllowedIP: dT.String() + "/32", PersistentKeepaliveSecs: 25},
	})
	d.applyPeers(t, []wgdevice.PeerSpec{
		{PublicKey: a.keys.PublicHex, AllowedIP: aT.String() + "/32"},
		{PublicKey: c.keys.PublicHex, AllowedIP: cT.String() + "/32"},
	})

	ports := map[string]string{
		"A": fmt.Sprintf("127.0.0.1:%d", a.eng.ListenPort()),
		"B": fmt.Sprintf("127.0.0.1:%d", b.eng.ListenPort()),
		"C": fmt.Sprintf("127.0.0.1:%d", c.eng.ListenPort()),
		"D": fmt.Sprintf("127.0.0.1:%d", d.eng.ListenPort()),
	}
	_ = a.eng.SetPeerEndpoint(b.keys.PublicHex, ports["B"])
	_ = a.eng.SetPeerEndpoint(d.keys.PublicHex, ports["D"])
	_ = b.eng.SetPeerEndpoint(a.keys.PublicHex, ports["A"])
	_ = b.eng.SetPeerEndpoint(c.keys.PublicHex, ports["C"])
	_ = c.eng.SetPeerEndpoint(b.keys.PublicHex, ports["B"])
	_ = c.eng.SetPeerEndpoint(d.keys.PublicHex, ports["D"])
	_ = d.eng.SetPeerEndpoint(a.keys.PublicHex, ports["A"])
	_ = d.eng.SetPeerEndpoint(c.keys.PublicHex, ports["C"])

	fwd := []byte("asym-forward")
	a.sendHost(cO, fwd)
	waitLocal(t, c, fwd, 8*time.Second)
	if b.fwd.C.Forwarded.Load() == 0 {
		t.Fatal("forward path must use B")
	}

	ret := []byte("asym-return")
	beforeD := d.fwd.C.Forwarded.Load()
	c.sendHost(aO, ret)
	waitLocal(t, a, ret, 8*time.Second)
	if d.fwd.C.Forwarded.Load() <= beforeD {
		t.Fatal("return path must use D")
	}
}

func TestIdleSixtyFourPeers(t *testing.T) {
	keys, err := wgdevice.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	tun := memtun.New(memtun.Config{Name: "idle64"})
	eng := wgdevice.Open(tun, conn.NewDefaultBind(), "idle64: ")
	t.Cleanup(eng.Close)

	peers := make([]wgdevice.PeerSpec, 0, 64)
	for i := 0; i < 64; i++ {
		pk, err := wgdevice.GenerateKeyPair()
		if err != nil {
			t.Fatal(err)
		}
		ip := netip.AddrFrom4([4]byte{198, 19, byte(i / 250), byte(i%250 + 1)})
		peers = append(peers, wgdevice.PeerSpec{
			PublicKey: pk.PublicHex,
			AllowedIP: ip.String() + "/32",
		})
	}
	if err := eng.Apply(wgdevice.DeviceSpec{
		PrivateKey: keys.PrivateHex,
		ListenPort: 0,
		Peers:      peers,
	}); err != nil {
		t.Fatal(err)
	}
	got, err := eng.Dev.IpcGet()
	if err != nil {
		t.Fatal(err)
	}
	view := wgdevice.ParseUAPIGet(got)
	if len(view.Peers) != 64 {
		t.Fatalf("peers=%d", len(view.Peers))
	}
}

func TestListenerRoamingEndpoint(t *testing.T) {
	aT := netip.MustParseAddr("198.19.0.31")
	bT := netip.MustParseAddr("198.19.0.32")
	aO := netip.MustParseAddr("198.18.0.31")
	bO := netip.MustParseAddr("198.18.0.32")

	a := newSpikeNode(t, "init", aT, aO,
		map[netip.Addr]struct{}{bT: {}},
		map[netip.Addr]forwarder.NextHop{bO: {ViaTransport: bT, LinkID: 1}})
	b := newSpikeNode(t, "listen", bT, bO,
		map[netip.Addr]struct{}{aT: {}},
		map[netip.Addr]forwarder.NextHop{aO: {ViaTransport: aT, LinkID: 1}})

	// B is listener: no endpoint configured.
	a.applyPeers(t, []wgdevice.PeerSpec{{
		PublicKey: b.keys.PublicHex, AllowedIP: bT.String() + "/32", PersistentKeepaliveSecs: 25,
	}})
	b.applyPeers(t, []wgdevice.PeerSpec{{
		PublicKey: a.keys.PublicHex, AllowedIP: aT.String() + "/32", PersistentKeepaliveSecs: 0,
	}})
	bEP := fmt.Sprintf("127.0.0.1:%d", b.eng.ListenPort())
	if err := a.eng.SetPeerEndpoint(b.keys.PublicHex, bEP); err != nil {
		t.Fatal(err)
	}
	// Do not set A's endpoint on B — roaming should learn it.

	payload := []byte("roam-ping")
	a.sendHost(bO, payload)
	waitLocal(t, b, payload, 8*time.Second)

	got, err := b.eng.Dev.IpcGet()
	if err != nil {
		t.Fatal(err)
	}
	view := wgdevice.ParseUAPIGet(got)
	if len(view.Peers) != 1 || view.Peers[0].Endpoint == "" {
		t.Fatalf("listener must learn endpoint via roaming: %+v", view.Peers)
	}
}
