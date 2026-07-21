package wgdevice

import (
	"fmt"
	"strings"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"

	"anylink/internal/dataplane/memtun"
)

// Engine owns one wireguard-go Device, its MemTUN, and Bind (§40.5 / §31.5).
type Engine struct {
	Dev  *device.Device
	TUN  *memtun.MemTUN
	Bind conn.Bind
	Spec DeviceSpec
}

// Open creates a Device around an already-constructed MemTUN and Bind.
// Caller must Close the Engine; closing also closes the Device (and TUN via Device.Close).
func Open(tun *memtun.MemTUN, bind conn.Bind, logPrefix string) *Engine {
	if logPrefix == "" {
		logPrefix = "anylink-wg: "
	}
	logger := device.NewLogger(device.LogLevelError, logPrefix)
	dev := device.NewDevice(tun, bind, logger)
	return &Engine{Dev: dev, TUN: tun, Bind: bind}
}

// Apply configures peers via UAPI, brings the device up if needed, and verifies IpcGet (§31.5).
func (e *Engine) Apply(spec DeviceSpec) error {
	if e == nil || e.Dev == nil {
		return fmt.Errorf("wgdevice: nil engine")
	}
	if err := e.Dev.IpcSet(BuildUAPI(spec)); err != nil {
		return fmt.Errorf("wgdevice: IpcSet: %w", err)
	}
	if err := e.Dev.Up(); err != nil {
		return fmt.Errorf("wgdevice: Up: %w", err)
	}
	got, err := e.Dev.IpcGet()
	if err != nil {
		return fmt.Errorf("wgdevice: IpcGet: %w", err)
	}
	view := ParseUAPIGet(got)
	want := spec
	if want.ListenPort == 0 {
		want.ListenPort = view.ListenPort
	}
	if err := VerifyPeers(want, view); err != nil {
		return err
	}
	e.Spec = want
	return nil
}

// UpsertPeer adds or updates a single peer without wiping other peers.
func (e *Engine) UpsertPeer(p PeerSpec) error {
	if e == nil || e.Dev == nil {
		return fmt.Errorf("wgdevice: nil engine")
	}
	if err := e.Dev.IpcSet(BuildUpsertPeerUAPI(p)); err != nil {
		return fmt.Errorf("wgdevice: upsert peer: %w", err)
	}
	pub := normalizeHex(p.PublicKey)
	found := false
	for i := range e.Spec.Peers {
		if normalizeHex(e.Spec.Peers[i].PublicKey) == pub {
			e.Spec.Peers[i] = p
			found = true
			break
		}
	}
	if !found {
		e.Spec.Peers = append(e.Spec.Peers, p)
	}
	return nil
}

// SetPeerEndpoint updates one peer's endpoint after listen ports are known.
func (e *Engine) SetPeerEndpoint(peerPublicHex, endpoint string) error {
	cfg := fmt.Sprintf("public_key=%s\nendpoint=%s\n", normalizeHex(peerPublicHex), endpoint)
	if err := e.Dev.IpcSet(cfg); err != nil {
		return fmt.Errorf("wgdevice: set endpoint: %w", err)
	}
	return nil
}

// ListenPort returns the verified listen port after Apply.
func (e *Engine) ListenPort() uint16 {
	return e.Spec.ListenPort
}

// Close shuts down the Device (which closes the TUN).
func (e *Engine) Close() {
	if e == nil || e.Dev == nil {
		return
	}
	e.Dev.Close()
}

// WaitAlive is a tiny helper for tests: IpcGet must succeed and contain private_key.
func (e *Engine) WaitAlive() error {
	s, err := e.Dev.IpcGet()
	if err != nil {
		return err
	}
	if !strings.Contains(s, "private_key=") {
		return fmt.Errorf("wgdevice: unexpected IpcGet")
	}
	return nil
}
