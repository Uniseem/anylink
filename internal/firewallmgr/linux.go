//go:build linux

package firewallmgr

import (
	"fmt"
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
	if err := validateInterfaceName(intent.InterfaceName); err != nil {
		return err
	}
	if err := validateFirewallIntent(intent); err != nil {
		return err
	}
	if err := tableExists(); err == nil {
		script = "delete table inet wiremesh\n" + script
	}
	tmp, err := os.CreateTemp(filepath.Dir(b.ScriptPath), ".wiremesh-nft-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}()
	if _, err := tmp.Write([]byte(script)); err != nil {
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if out, err := exec.Command("nft", "-c", "-f", tmpPath).CombinedOutput(); err != nil {
		return fmt.Errorf("firewallmgr: nft validation: %w: %s", err, string(out))
	}
	if out, err := exec.Command("nft", "-f", tmpPath).CombinedOutput(); err != nil {
		return fmt.Errorf("firewallmgr: nft apply: %w: %s", err, string(out))
	}
	return os.Rename(tmpPath, b.ScriptPath)
}

func tableExists() error {
	return exec.Command("nft", "list", "table", "inet", "wiremesh").Run()
}

func validateInterfaceName(name string) error {
	if name == "" {
		return nil
	}
	if sanitize(name) != name {
		return fmt.Errorf("firewallmgr: unsafe interface name %q", name)
	}
	return nil
}

func validateFirewallIntent(intent Intent) error {
	for name := range intent.MemberSets {
		if name == "" || sanitize(name) != name {
			return fmt.Errorf("firewallmgr: unsafe set name %q", name)
		}
	}
	for _, rule := range intent.ForwardRules {
		if _, ok := intent.MemberSets[rule.SourceSet]; !ok {
			return fmt.Errorf("firewallmgr: unknown source set %q", rule.SourceSet)
		}
		if _, ok := intent.MemberSets[rule.DestinationSet]; !ok {
			return fmt.Errorf("firewallmgr: unknown destination set %q", rule.DestinationSet)
		}
		if rule.Action != "accept" && rule.Action != "drop" {
			return fmt.Errorf("firewallmgr: unsupported action %q", rule.Action)
		}
	}
	return nil
}

func (b *LinuxBackend) State() (*Intent, error) {
	_, err := os.ReadFile(b.ScriptPath)
	if err != nil {
		return nil, err
	}
	return &Intent{MemberSets: map[string][]string{}}, nil
}
