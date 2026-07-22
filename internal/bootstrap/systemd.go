package bootstrap

import (
	"fmt"
	"os"
	"path/filepath"
)

const systemdUnitName = "wiremesh-agent.service"

// InstallSystemd writes a systemd unit under dataDir/systemd (§7.3 step 10).
func InstallSystemd(dataDir, agentBinary string) error {
	if agentBinary == "" {
		agentBinary = "/usr/local/bin/wiremesh-agent"
	}
	unit := fmt.Sprintf(`[Unit]
Description=WireMesh Agent
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=%s run --data-dir %s
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
`, agentBinary, dataDir)
	dir := filepath.Join(dataDir, "systemd")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, systemdUnitName), []byte(unit), 0o644)
}
