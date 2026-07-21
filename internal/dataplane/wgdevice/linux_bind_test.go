//go:build linux

package wgdevice_test

import (
	"fmt"
	"net/netip"
	"testing"
	"time"

	"anylink/internal/dataplane/forwarder"
	"anylink/internal/dataplane/memtun"
	"anylink/internal/dataplane/wgbind"
	"anylink/internal/dataplane/wgdevice"
)

// TestLinuxAnylinkBindSmoke verifies Device+MemTUN+AnylinkBind on Linux (CI gate).
func TestLinuxAnylinkBindSmoke(t *testing.T) {
	aT := netip.MustParseAddr("198.19.0.41")
	bT := netip.MustParseAddr("198.19.0.42")
	aO := netip.MustParseAddr("198.18.0.41")
	bO := netip.MustParseAddr("198.18.0.42")

	ak, err := wgdevice.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	bk, err := wgdevice.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}

	aBind, err := wgbind.NewDefault()
	if err != nil {
		t.Fatal(err)
	}
	bBind, err := wgbind.NewDefault()
	if err != nil {
		t.Fatal(err)
	}
	aTun := memtun.New(memtun.Config{Name: "la"})
	bTun := memtun.New(memtun.Config{Name: "lb"})
	aEng := wgdevice.Open(aTun, aBind, "la: ")
	bEng := wgdevice.Open(bTun, bBind, "lb: ")
	t.Cleanup(aEng.Close)
	t.Cleanup(bEng.Close)

	aFwd := forwarder.New(forwarder.Config{
		SelfOverlay: aO, SelfTransport: aT,
		OverlayCIDR: netip.MustParsePrefix("198.18.0.0/16"),
		Peers:       map[netip.Addr]struct{}{bT: {}},
		FIB:         map[netip.Addr]forwarder.NextHop{bO: {ViaTransport: bT, LinkID: 1}},
	})
	bFwd := forwarder.New(forwarder.Config{
		SelfOverlay: bO, SelfTransport: bT,
		OverlayCIDR: netip.MustParsePrefix("198.18.0.0/16"),
		Peers:       map[netip.Addr]struct{}{aT: {}},
		FIB:         map[netip.Addr]forwarder.NextHop{aO: {ViaTransport: aT, LinkID: 1}},
	})

	stop := make(chan struct{})
	defer close(stop)
	run := func(tun *memtun.MemTUN, fwd *forwarder.Forwarder) {
		go func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				pkt, ok := tun.FromWGQueue().TryDequeue()
				if !ok {
					time.Sleep(2 * time.Millisecond)
					continue
				}
				toWG, local := fwd.HandleWGPlaintext(pkt)
				for _, p := range toWG {
					_ = tun.InjectOutbound(p)
				}
				_ = local
			}
		}()
	}
	run(aTun, aFwd)
	run(bTun, bFwd)

	if err := aEng.Apply(wgdevice.DeviceSpec{
		PrivateKey: ak.PrivateHex,
		Peers: []wgdevice.PeerSpec{{
			PublicKey: bk.PublicHex, AllowedIP: bT.String() + "/32", PersistentKeepaliveSecs: 25,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := bEng.Apply(wgdevice.DeviceSpec{
		PrivateKey: bk.PrivateHex,
		Peers: []wgdevice.PeerSpec{{
			PublicKey: ak.PublicHex, AllowedIP: aT.String() + "/32",
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := aEng.SetPeerEndpoint(bk.PublicHex, fmt.Sprintf("127.0.0.1:%d", bEng.ListenPort())); err != nil {
		t.Fatal(err)
	}
	if err := bEng.SetPeerEndpoint(ak.PublicHex, fmt.Sprintf("127.0.0.1:%d", aEng.ListenPort())); err != nil {
		t.Fatal(err)
	}

	inner := mustIPv4(aO, bO, []byte("linux-bind"))
	toWG, _ := aFwd.HandleHostPacket(inner)
	for _, p := range toWG {
		_ = aTun.InjectOutbound(p)
	}

	deadline := time.After(8 * time.Second)
	for {
		if bFwd.C.DeliveredLocal.Load() > 0 {
			return
		}
		select {
		case <-deadline:
			t.Fatal("AnylinkBind path: no local delivery")
		case <-time.After(20 * time.Millisecond):
		}
	}
}
