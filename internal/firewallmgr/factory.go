//go:build !linux

package firewallmgr

import "github.com/FengYuchen1314/anylink/internal/apperror"

type LinuxBackend struct{}

func NewLinuxBackend(string) *LinuxBackend { return &LinuxBackend{} }
func (b *LinuxBackend) Apply(Intent) error { return errNotLinux }
func (b *LinuxBackend) State() (*Intent, error) {
	return nil, errNotLinux
}

var errNotLinux = errString(apperror.NotImplemented)

type errString string

func (e errString) Error() string { return string(e) }

func NewDefaultBackend() (Backend, error) { return NewLinuxBackend(""), nil }
