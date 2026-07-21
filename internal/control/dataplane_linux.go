//go:build linux

package control

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"

	"anylink/internal/dataplane/memtun"
	"anylink/internal/dataplane/overlaytun"
	"anylink/internal/dataplane/wgbind"
	"anylink/internal/dataplane/wgdevice"
)

// startDataplane brings up MemTUN + AnylinkBind + WireGuard, and best-effort Overlay TUN bridge.
func startDataplane(root string, cj *ControlJSON) (*Dataplane, error) {
	privPath := filepath.Join(root, "identity", "wg_private.key")
	privHex, err := os.ReadFile(privPath)
	if err != nil {
		return nil, err
	}
	priv := strings.TrimSpace(string(privHex))
	bind, err := wgbind.NewDefault()
	if err != nil {
		return &Dataplane{Status: DataplaneStatus{Enabled: false, Reason: err.Error()}}, nil
	}
	mtu := cj.OverlayMTU
	if mtu <= 0 {
		mtu = 1280
	}
	tun := memtun.New(memtun.Config{Name: "anylink-ctrl", MTU: mtu + 20})
	eng := wgdevice.Open(tun, bind, "ctrl-wg: ")
	port := uint16(cj.ListenWG)
	if err := eng.Apply(wgdevice.DeviceSpec{
		PrivateKey: priv,
		ListenPort: port,
	}); err != nil {
		eng.Close()
		return nil, fmt.Errorf("control: dataplane apply: %w", err)
	}
	if err := eng.WaitAlive(); err != nil {
		eng.Close()
		return nil, err
	}

	status := DataplaneStatus{
		Enabled: true, ListenPort: eng.ListenPort(), Alive: true,
	}
	fwd := forwarderFromControl(cj)
	ctx, cancel := context.WithCancel(context.Background())

	var stopBridge func()
	overlayAddr := netip.PrefixFrom(parseAddr(cj.OverlayIP), 32)
	ov, err := overlaytun.Open(overlaytun.Config{
		Name:        "anylink0",
		Addr:        overlayAddr,
		OverlayCIDR: parsePrefix(cj.OverlayCIDR),
		MTU:         mtu,
	})
	if err != nil {
		status.Reason = "overlay_tun: " + err.Error()
	} else {
		var bst overlaytun.BridgeStatus
		stopBridge, bst = overlaytun.StartBridge(ctx, ov, tun, fwd)
		status.OverlayTUN = bst.Running
		status.OverlayName = bst.Overlay
		status.Forwarding = bst.Running
		if !bst.Running {
			status.Reason = bst.Reason
			_ = ov.Close()
		}
	}

	return &Dataplane{
		Status: status,
		eng:    eng,
		close: func() {
			cancel()
			if stopBridge != nil {
				stopBridge()
			}
			eng.Close()
		},
	}, nil
}
