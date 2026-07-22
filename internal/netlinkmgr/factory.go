package netlinkmgr

// NewDefaultBackend returns the Linux netlink backend when available.
func NewDefaultBackend() (Backend, error) {
	return NewLinuxBackend()
}
