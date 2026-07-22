package control

import (
	"fmt"
	"os"
	"path/filepath"
)

const controlSystemdUnit = "wiremesh-control.service"

// Install writes controller data via Init and drops a systemd unit template.
func Install(cfg InitConfig) error {
	if err := Init(cfg); err != nil {
		return err
	}
	root := cfg.DataDir
	if root == "" {
		root = DefaultDataDir
	}
	bin, err := os.Executable()
	if err != nil {
		bin = "/usr/local/bin/wiremesh-control"
	}
	unit := fmt.Sprintf(`[Unit]
Description=WireMesh Controller
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=%s run --data-dir %s
Restart=on-failure
RestartSec=5
Environment=WIREMESH_ADMIN_PASSWORD=change-me

[Install]
WantedBy=multi-user.target
`, bin, root)
	dir := filepath.Join(root, "systemd")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, controlSystemdUnit), []byte(unit), 0o644)
}
