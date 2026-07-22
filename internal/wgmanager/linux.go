//go:build linux

package wgmanager

import (
	"errors"
	"fmt"
	"time"

	"github.com/vishvananda/netlink"
	"golang.zx2c4.com/wireguard/wgctrl"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

// LinuxBackend applies config through wgctrl (T05).
type LinuxBackend struct {
	client *wgctrl.Client
}

func NewLinuxBackend() (*LinuxBackend, error) {
	c, err := wgctrl.New()
	if err != nil {
		return nil, err
	}
	return &LinuxBackend{client: c}, nil
}

func (b *LinuxBackend) Apply(cfg DeviceConfig) error {
	if b == nil || b.client == nil {
		return fmt.Errorf("wgmanager: nil linux backend")
	}
	peers := make([]wgtypes.PeerConfig, 0, len(cfg.Peers))
	for _, p := range cfg.Peers {
		var keep *time.Duration
		if p.PersistentKeepalive > 0 {
			d := p.PersistentKeepalive
			keep = &d
		}
		peers = append(peers, wgtypes.PeerConfig{
			PublicKey:                   p.PublicKey,
			Endpoint:                    p.Endpoint,
			PersistentKeepaliveInterval: keep,
			AllowedIPs:                  p.AllowedIPs,
			ReplaceAllowedIPs:           p.ReplaceAllowedIPs,
		})
	}
	wgCfg := wgtypes.Config{
		PrivateKey:   &cfg.PrivateKey,
		ListenPort:   intPtr(cfg.ListenPort),
		Peers:        peers,
		ReplacePeers: true,
	}
	link, err := ensureWireGuardLink(cfg.InterfaceName)
	if err != nil {
		return err
	}
	if err := b.client.ConfigureDevice(cfg.InterfaceName, wgCfg); err != nil {
		return err
	}
	if err := netlink.LinkSetUp(link); err != nil {
		return fmt.Errorf("wgmanager: bring up %s: %w", cfg.InterfaceName, err)
	}
	return nil
}

func ensureWireGuardLink(name string) (netlink.Link, error) {
	if name == "" {
		return nil, fmt.Errorf("wgmanager: interface name required")
	}
	link, err := netlink.LinkByName(name)
	if err == nil {
		if link.Type() != "wireguard" {
			return nil, fmt.Errorf("wgmanager: interface %s exists with type %s", name, link.Type())
		}
		return link, nil
	}
	var notFound netlink.LinkNotFoundError
	if !errors.As(err, &notFound) {
		return nil, fmt.Errorf("wgmanager: lookup interface %s: %w", name, err)
	}
	attrs := netlink.NewLinkAttrs()
	attrs.Name = name
	link = &netlink.GenericLink{LinkAttrs: attrs, LinkType: "wireguard"}
	if err := netlink.LinkAdd(link); err != nil {
		// A concurrent/recovered apply may have created it between lookup and add.
		if existing, lookupErr := netlink.LinkByName(name); lookupErr == nil && existing.Type() == "wireguard" {
			return existing, nil
		}
		return nil, fmt.Errorf("wgmanager: create interface %s: %w", name, err)
	}
	return link, nil
}

func (b *LinuxBackend) State(name string) (*DeviceState, error) {
	dev, err := b.client.Device(name)
	if err != nil {
		return nil, err
	}
	out := &DeviceState{InterfaceName: name, ListenPort: uint16(dev.ListenPort)}
	for _, p := range dev.Peers {
		pm := PeerMetrics{
			PublicKey:    p.PublicKey.String(),
			AllowedIPs:   allowedStrings(p.AllowedIPs),
			TxBytes:      p.TransmitBytes,
			RxBytes:      p.ReceiveBytes,
			PersistentKA: int(p.PersistentKeepaliveInterval / time.Second),
		}
		if p.Endpoint != nil {
			pm.Endpoint = p.Endpoint.String()
		}
		if !p.LastHandshakeTime.IsZero() {
			t := p.LastHandshakeTime
			pm.LastHandshake = &t
		}
		out.Peers = append(out.Peers, pm)
	}
	return out, nil
}

func intPtr(v int) *int {
	if v == 0 {
		return nil
	}
	return &v
}
