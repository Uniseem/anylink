//go:build !linux

package netlinkmgr

import "github.com/FengYuchen1314/anylink/internal/apperror"

// NewLinuxBackend is unavailable off Linux.
func NewLinuxBackend() (*LinuxBackend, error) {
	return nil, errNotLinux
}

// LinuxBackend is a stub off Linux.
type LinuxBackend struct{}

func (b *LinuxBackend) Apply(intent NetlinkIntent) error { return errNotLinux }
func (b *LinuxBackend) State(linkName string) (*LinkState, error) {
	return nil, errNotLinux
}

var errNotLinux = errString(apperror.NotImplemented)

type errString string

func (e errString) Error() string { return string(e) }
