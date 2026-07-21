package control

// DataplaneStatus is reported on /healthz.
type DataplaneStatus struct {
	Enabled    bool   `json:"enabled"`
	ListenPort uint16 `json:"listen_port,omitempty"`
	Alive      bool   `json:"alive"`
	Reason     string `json:"reason,omitempty"`
}

// Dataplane is the control-node WG MemTUN stack (§30.1: same process as Controller/UI).
type Dataplane struct {
	Status DataplaneStatus
	close  func()
}

func (d *Dataplane) Close() {
	if d != nil && d.close != nil {
		d.close()
		d.close = nil
	}
}
