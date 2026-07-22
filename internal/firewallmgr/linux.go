//go:build linux

package firewallmgr

import (
	"os"
	"os/exec"
	"path/filepath"
)

// LinuxBackend applies nftables via atomic file replace (T07).
type LinuxBackend struct {
	ScriptPath string
}

func NewLinuxBackend(path string) *LinuxBackend {
	if path == "" {
		path = "/var/lib/wiremesh/nftables/wiremesh.nft"
	}
	return &LinuxBackend{ScriptPath: path}
}

func (b *LinuxBackend) Apply(intent Intent) error {
	script := RenderNFTScript(intent)
	if err := os.MkdirAll(filepath.Dir(b.ScriptPath), 0o700); err != nil {
		return err
	}
	tmp := b.ScriptPath + ".tmp"
	if err := os.WriteFile(tmp, []byte(script), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, b.ScriptPath); err != nil {
		return err
	}
	cmd := exec.Command("nft", "-f", b.ScriptPath)
	return cmd.Run()
}

func (b *LinuxBackend) State() (*Intent, error) {
	_, err := os.ReadFile(b.ScriptPath)
	if err != nil {
		return nil, err
	}
	return &Intent{MemberSets: map[string][]string{}}, nil
}
