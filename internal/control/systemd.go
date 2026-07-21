package control

import "fmt"

// SystemdUnit returns an anylink-control unit that ExecStarts control run (§10.1).
func SystemdUnit(binaryPath, dataDir string) string {
	return fmt.Sprintf(`[Unit]
Description=Anylink Control (management plane)
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=%s control run --data-dir=%s
Restart=on-failure
RestartSec=2
LimitNOFILE=65536

[Install]
WantedBy=multi-user.target
`, binaryPath, dataDir)
}
