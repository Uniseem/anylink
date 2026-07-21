//go:build !linux

package control

// startDataplane is a no-op off Linux; AnylinkBind/v1 dataplane is Linux-only (§31.4).
func startDataplane(root string, cj *ControlJSON) (*Dataplane, error) {
	_ = root
	_ = cj
	return &Dataplane{
		Status: DataplaneStatus{Enabled: false, Alive: false, Reason: "linux_only"},
	}, nil
}
