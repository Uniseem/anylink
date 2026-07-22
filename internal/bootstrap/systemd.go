package bootstrap

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const systemdUnitName = "wiremesh-agent.service"

// InstallSystemd writes the canonical unit under the node data directory.
func InstallSystemd(dataDir, agentBinary string) error {
	if agentBinary == "" {
		agentBinary = filepath.Join(dataDir, "bin", "wiremesh-agent")
	}
	execStart := systemdArg(agentBinary) + " run --data-dir " + systemdArg(dataDir)
	unit := fmt.Sprintf(`[Unit]
Description=WireMesh Agent
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=%s
Restart=on-failure
RestartSec=5
UMask=0077
NoNewPrivileges=true
CapabilityBoundingSet=CAP_NET_ADMIN
AmbientCapabilities=CAP_NET_ADMIN
ProtectSystem=strict
ReadWritePaths=%s

[Install]
WantedBy=multi-user.target
`, execStart, systemdArg(dataDir))
	dir := filepath.Join(dataDir, "systemd")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, systemdUnitName), []byte(unit), 0o644)
}

// ActivateSystemd installs, enables and starts the agent unit. Bootstrap is
// expected to run via sudo; silently leaving only a template is never success.
func ActivateSystemd(dataDir string) error {
	if os.Getenv("WIREMESH_SKIP_SYSTEMD") == "1" {
		return nil
	}
	if runtime.GOOS != "linux" {
		return fmt.Errorf("bootstrap: node installation requires Linux")
	}
	if os.Geteuid() != 0 {
		return fmt.Errorf("bootstrap: node installation must run as root")
	}
	systemctl, err := exec.LookPath("systemctl")
	if err != nil {
		return fmt.Errorf("bootstrap: systemd is required: %w", err)
	}
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return fmt.Errorf("bootstrap: systemd is not running")
	}
	src := filepath.Join(dataDir, "systemd", systemdUnitName)
	raw, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join("/etc/systemd/system", systemdUnitName), raw, 0o644); err != nil {
		return err
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", "--now", systemdUnitName}, {"is-active", "--quiet", systemdUnitName}} {
		out, err := exec.Command(systemctl, args...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("bootstrap: systemctl %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

func systemdArg(s string) string {
	return strings.ReplaceAll(strconv.Quote(s), "%", "%%")
}
