//go:build linux

package overlaytun

import (
	"fmt"
	"net/netip"
	"os/exec"
	"strings"

	"golang.zx2c4.com/wireguard/tun"
)

type linuxDevice struct {
	dev  tun.Device
	name string
	mtu  int
}

// Open creates a Linux Overlay TUN (IFF_TUN style via wireguard-go CreateTUN) (§5.3).
func Open(cfg Config) (PacketIO, error) {
	name := cfg.Name
	if name == "" {
		name = "anylink0"
	}
	mtu := cfg.MTU
	if mtu <= 0 {
		mtu = 1280
	}
	dev, err := tun.CreateTUN(name, mtu)
	if err != nil {
		return nil, fmt.Errorf("overlaytun: CreateTUN: %w", err)
	}
	actual, err := dev.Name()
	if err != nil {
		_ = dev.Close()
		return nil, err
	}
	d := &linuxDevice{dev: dev, name: actual, mtu: mtu}
	if !cfg.SkipNetlink {
		if err := configureInterface(actual, cfg.Addr, cfg.OverlayCIDR, mtu); err != nil {
			_ = d.Close()
			return nil, err
		}
	}
	return d, nil
}

func (d *linuxDevice) Name() string { return d.name }

func (d *linuxDevice) ReadPacket(buf []byte) (int, error) {
	bufs := [][]byte{buf}
	sizes := []int{0}
	n, err := d.dev.Read(bufs, sizes, 0)
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, nil
	}
	return sizes[0], nil
}

func (d *linuxDevice) WritePacket(pkt []byte) (int, error) {
	bufs := [][]byte{pkt}
	n, err := d.dev.Write(bufs, 0)
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, nil
	}
	return len(pkt), nil
}

func (d *linuxDevice) Close() error {
	if d.dev == nil {
		return nil
	}
	err := d.dev.Close()
	d.dev = nil
	return err
}

func configureInterface(name string, addr, overlay netip.Prefix, mtu int) error {
	if !addr.IsValid() {
		return fmt.Errorf("overlaytun: invalid addr")
	}
	run := func(args ...string) error {
		cmd := exec.Command(args[0], args[1:]...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("%v: %s (%w)", args, strings.TrimSpace(string(out)), err)
		}
		return nil
	}
	if err := run("ip", "link", "set", "dev", name, "mtu", fmt.Sprintf("%d", mtu)); err != nil {
		return err
	}
	_ = run("ip", "addr", "flush", "dev", name)
	if err := run("ip", "addr", "add", addr.String(), "dev", name); err != nil {
		return err
	}
	if err := run("ip", "link", "set", "dev", name, "up"); err != nil {
		return err
	}
	if overlay.IsValid() {
		// Best-effort overlay route via the TUN; ignore if already present.
		_ = run("ip", "route", "replace", overlay.String(), "dev", name)
	}
	return nil
}
