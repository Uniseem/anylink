//go:build linux

package control

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"anylink/internal/dataplane/memtun"
	"anylink/internal/dataplane/wgbind"
	"anylink/internal/dataplane/wgdevice"
)

// startDataplane brings up MemTUN + AnylinkBind + WireGuard Device for the controller node.
func startDataplane(root string, cj *ControlJSON) (*Dataplane, error) {
	privPath := filepath.Join(root, "identity", "wg_private.key")
	privHex, err := os.ReadFile(privPath)
	if err != nil {
		return nil, err
	}
	priv := strings.TrimSpace(string(privHex))
	bind, err := wgbind.NewDefault()
	if err != nil {
		return &Dataplane{Status: DataplaneStatus{Enabled: false, Reason: err.Error()}}, nil
	}
	tun := memtun.New(memtun.Config{Name: "anylink-ctrl"})
	eng := wgdevice.Open(tun, bind, "ctrl-wg: ")
	port := uint16(cj.ListenWG)
	if err := eng.Apply(wgdevice.DeviceSpec{
		PrivateKey: priv,
		ListenPort: port,
	}); err != nil {
		eng.Close()
		return nil, fmt.Errorf("control: dataplane apply: %w", err)
	}
	if err := eng.WaitAlive(); err != nil {
		eng.Close()
		return nil, err
	}
	return &Dataplane{
		Status: DataplaneStatus{
			Enabled: true, ListenPort: eng.ListenPort(), Alive: true,
		},
		close: eng.Close,
	}, nil
}
