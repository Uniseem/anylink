//go:build !linux

package wgmanager

import "github.com/FengYuchen1314/anylink/internal/apperror"

// NewLinuxBackend is unavailable off Linux.
func NewLinuxBackend() (*LinuxBackend, error) {
	return nil, errNotLinux
}

// LinuxBackend is a stub type off Linux.
type LinuxBackend struct{}

func (b *LinuxBackend) Apply(cfg DeviceConfig) error { return errNotLinux }
func (b *LinuxBackend) State(name string) (*DeviceState, error) {
	return nil, errNotLinux
}

var errNotLinux = errString(apperror.NotImplemented)

type errString string

func (e errString) Error() string { return string(e) }
