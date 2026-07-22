package wgmanager

// NewDefaultBackend returns the Linux wgctrl backend when available.
func NewDefaultBackend() (Backend, error) {
	return NewLinuxBackend()
}
