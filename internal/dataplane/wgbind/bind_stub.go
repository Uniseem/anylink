//go:build !linux

package wgbind

import "golang.zx2c4.com/wireguard/conn"

type bindPlatform struct{}

// NewDefault returns ErrUnsupportedPlatform on non-Linux (v1 runtime is Linux-only).
func NewDefault() (*AnylinkBind, error) {
	return nil, ErrUnsupportedPlatform
}

func (b *AnylinkBind) Open(port uint16) ([]conn.ReceiveFunc, uint16, error) {
	return nil, 0, ErrUnsupportedPlatform
}

func (b *AnylinkBind) Close() error {
	return b.inner.Close()
}

func (b *AnylinkBind) Send(bufs [][]byte, ep conn.Endpoint) error {
	return ErrUnsupportedPlatform
}
