package control

import (
	"net/netip"

	"anylink/internal/dataplane/forwarder"
)

// DataplaneStatus is reported on /healthz.
type DataplaneStatus struct {
	Enabled     bool   `json:"enabled"`
	ListenPort  uint16 `json:"listen_port,omitempty"`
	Alive       bool   `json:"alive"`
	OverlayTUN  bool   `json:"overlay_tun"`
	OverlayName string `json:"overlay_name,omitempty"`
	Forwarding  bool   `json:"forwarding"`
	Reason      string `json:"reason,omitempty"`
}

// Dataplane is the control-node WG MemTUN (+ optional Overlay TUN) stack (§30.1).
type Dataplane struct {
	Status DataplaneStatus
	close  func()
}

func (d *Dataplane) Close() {
	if d != nil && d.close != nil {
		d.close()
		d.close = nil
	}
}

func parseAddr(s string) netip.Addr {
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Addr{}
	}
	return a
}

func parsePrefix(s string) netip.Prefix {
	p, err := netip.ParsePrefix(s)
	if err != nil {
		return netip.Prefix{}
	}
	return p
}

func forwarderFromControl(cj *ControlJSON) *forwarder.Forwarder {
	overlay := parsePrefix(cj.OverlayCIDR)
	selfO := parseAddr(cj.OverlayIP)
	selfT := parseAddr(cj.TransportIP)
	mtu := cj.OverlayMTU
	if mtu <= 0 {
		mtu = 1280
	}
	return forwarder.New(forwarder.Config{
		SelfOverlay:   selfO,
		SelfTransport: selfT,
		OverlayCIDR:   overlay,
		OverlayMTU:    mtu,
		Peers:         map[netip.Addr]struct{}{},
		FIB:           map[netip.Addr]forwarder.NextHop{},
	})
}
