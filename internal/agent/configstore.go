package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ConfigStore manages desired config versions on disk (§16.1).
type ConfigStore struct {
	Root string
}

func NewConfigStore(root string) *ConfigStore {
	if root == "" {
		root = DefaultDataDir
	}
	return &ConfigStore{Root: root}
}

func (s *ConfigStore) EnsureLayout() error {
	for _, d := range []string{
		"config/versions", "config", "state", "cache/assets", "logs",
	} {
		if err := os.MkdirAll(filepath.Join(s.Root, d), 0o700); err != nil {
			return err
		}
	}
	return nil
}

// ActiveVersion reads config/active.ref.
func (s *ConfigStore) ActiveVersion() (int64, error) {
	b, err := os.ReadFile(filepath.Join(s.Root, "config", "active.ref"))
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	return strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
}

// StageVersion writes desired config without promoting active.ref.
func (s *ConfigStore) StageVersion(version int64, configJSON []byte) error {
	if err := s.EnsureLayout(); err != nil {
		return err
	}
	name := filepath.Join(s.Root, "config", "versions", fmt.Sprintf("%d.json", version))
	return writeAtomic(name, configJSON, 0o600)
}

// PromoteActive sets active.ref to version after successful apply.
func (s *ConfigStore) PromoteActive(version int64) error {
	return writeAtomic(filepath.Join(s.Root, "config", "active.ref"), []byte(strconv.FormatInt(version, 10)), 0o600)
}

// SaveDesired stores a desired config version atomically and updates active.ref when newer.
func (s *ConfigStore) SaveDesired(version int64, configJSON []byte) error {
	if err := s.StageVersion(version, configJSON); err != nil {
		return err
	}
	cur, _ := s.ActiveVersion()
	if version >= cur {
		return s.PromoteActive(version)
	}
	return nil
}

// Transaction tracks an in-progress config apply for crash recovery (§16.2).
type Transaction struct {
	Phase           string `json:"phase"`
	Version         int64  `json:"version"`
	PreviousVersion int64  `json:"previous_version,omitempty"`
	OperationID     string `json:"operation_id,omitempty"`
}

func (s *ConfigStore) SaveTransaction(tx *Transaction) error {
	if tx == nil {
		return s.ClearTransaction()
	}
	if err := s.EnsureLayout(); err != nil {
		return err
	}
	raw, err := json.Marshal(tx)
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(s.Root, "config", "transaction.json"), raw, 0o600)
}

// LoadVersion reads a staged config revision.
func (s *ConfigStore) LoadVersion(version int64) ([]byte, error) {
	return os.ReadFile(filepath.Join(s.Root, "config", "versions", fmt.Sprintf("%d.json", version)))
}

func (s *ConfigStore) LoadTransaction() (*Transaction, error) {
	b, err := os.ReadFile(filepath.Join(s.Root, "config", "transaction.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var tx Transaction
	if err := json.Unmarshal(b, &tx); err != nil {
		return nil, err
	}
	return &tx, nil
}

func (s *ConfigStore) ClearTransaction() error {
	p := filepath.Join(s.Root, "config", "transaction.json")
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// RecoverIncomplete clears dangling transactions until T11 applies configs.
func (s *ConfigStore) RecoverIncomplete() error {
	tx, err := s.LoadTransaction()
	if err != nil {
		return err
	}
	if tx == nil {
		return nil
	}
	if tx.Phase == "committed" {
		return s.ClearTransaction()
	}
	return nil
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	return nil
}
