//go:build linux

package firewallmgr

func NewDefaultBackend() (Backend, error) {
	return NewLinuxBackend(""), nil
}
