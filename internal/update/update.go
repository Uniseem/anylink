// Package update implements Release pre-stage, leaf-to-root ordering,
// dual-slot switch, and controller DB copy migration (T14 / §19).
package update

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

var (
	ErrPrestageIncomplete   = errors.New("update: assets not fully pre-staged")
	ErrNodeFailed           = errors.New("update: node update failed")
	ErrParentBlocked        = errors.New("update: parent layer blocked by child failure")
	ErrControlRollback      = errors.New("update: control binary+DB rolled back")
	ErrOpenEpoch            = errors.New("update: open epoch/operation blocks update")
	ErrIncompatibleProtocol = errors.New("update: protocol incompatible")
	ErrUnknownSlot          = errors.New("update: unknown slot")
	ErrHealthFailed         = errors.New("update: slot health check failed")
)

// Asset is a content-addressed release blob (§19.2).
type Asset struct {
	Digest string // lowercase hex sha256
	Bytes  []byte
}

// DigestOf returns sha256 hex of b.
func DigestOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Cache is a content-addressed pull-through cache directory.
type Cache struct {
	Dir string
}

func (c *Cache) Path(digest string) string {
	return filepath.Join(c.Dir, digest)
}

func (c *Cache) Has(digest string) bool {
	_, err := os.Stat(c.Path(digest))
	return err == nil
}

// Stage writes asset to .partial then renames to content-addressed path after hash verify.
func (c *Cache) Stage(a Asset) error {
	if a.Digest == "" {
		a.Digest = DigestOf(a.Bytes)
	}
	got := DigestOf(a.Bytes)
	if got != a.Digest {
		return fmt.Errorf("update: digest mismatch want %s got %s", a.Digest, got)
	}
	if err := os.MkdirAll(c.Dir, 0o755); err != nil {
		return err
	}
	partial := c.Path(a.Digest) + ".partial"
	if err := os.WriteFile(partial, a.Bytes, 0o644); err != nil {
		return err
	}
	final := c.Path(a.Digest)
	if err := os.Rename(partial, final); err != nil {
		_ = os.Remove(partial)
		return err
	}
	return nil
}

// Prestage ensures all required digests exist before an update wave (§19.3).
func Prestage(cache *Cache, required []Asset) error {
	for _, a := range required {
		if cache.Has(a.Digest) {
			continue
		}
		if len(a.Bytes) == 0 {
			return fmt.Errorf("%w: missing %s", ErrPrestageIncomplete, a.Digest)
		}
		if err := cache.Stage(a); err != nil {
			return err
		}
	}
	for _, a := range required {
		if !cache.Has(a.Digest) {
			return fmt.Errorf("%w: missing %s", ErrPrestageIncomplete, a.Digest)
		}
	}
	return nil
}

// Node is a control-tree node used only for update depth ordering.
type Node struct {
	ID       uint64
	ParentID uint64 // 0 = control root
	Depth    int    // 0 = control
}

// LeafToRootOrder returns nodes deepest-first, then by ID for determinism (§19.4).
// Control root (depth 0) is always last.
func LeafToRootOrder(nodes []Node) []Node {
	out := append([]Node(nil), nodes...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Depth != out[j].Depth {
			return out[i].Depth > out[j].Depth
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Layers groups leaf-to-root order into depth layers (deepest first).
func Layers(ordered []Node) [][]Node {
	if len(ordered) == 0 {
		return nil
	}
	var layers [][]Node
	curDepth := ordered[0].Depth
	var layer []Node
	for _, n := range ordered {
		if n.Depth != curDepth {
			layers = append(layers, layer)
			layer = nil
			curDepth = n.Depth
		}
		layer = append(layer, n)
	}
	if len(layer) > 0 {
		layers = append(layers, layer)
	}
	return layers
}

// Slot is A or B dual-slot layout (§19.5).
type Slot string

const (
	SlotA Slot = "A"
	SlotB Slot = "B"
)

func otherSlot(s Slot) Slot {
	if s == SlotA {
		return SlotB
	}
	return SlotA
}

// SlotManager flips current.ref between A/B with rollback on health failure.
type SlotManager struct {
	mu      sync.Mutex
	Root    string
	Current Slot
	Healthy map[Slot]bool
	Running Slot
}

func NewSlotManager(root string, current Slot) *SlotManager {
	return &SlotManager{
		Root:    root,
		Current: current,
		Healthy: map[Slot]bool{SlotA: true, SlotB: false},
		Running: current,
	}
}

func (m *SlotManager) Inactive() Slot { return otherSlot(m.Current) }

// WriteInactive stages bytes into the inactive slot directory.
func (m *SlotManager) WriteInactive(payload []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	dir := filepath.Join(m.Root, "slots", string(m.Inactive()))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "agent"), payload, 0o755)
}

// Switch attempts Launcher-style cutover; on health failure restores old slot (§19.5).
func (m *SlotManager) Switch(healthOK bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	old := m.Current
	next := otherSlot(old)
	m.Running = next
	m.Current = next
	m.Healthy[next] = healthOK
	if err := m.writeCurrentRef(next); err != nil {
		m.Current = old
		m.Running = old
		return err
	}
	if !healthOK {
		m.Current = old
		m.Running = old
		m.Healthy[next] = false
		_ = m.writeCurrentRef(old)
		return ErrHealthFailed
	}
	return nil
}

func (m *SlotManager) writeCurrentRef(s Slot) error {
	path := filepath.Join(m.Root, "current.ref")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(s), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Planner runs leaf-to-root waves; a failure blocks parent layers (§19.4 gate).
type Planner struct {
	mu           sync.Mutex
	Failed       map[uint64]error
	Updated      map[uint64]bool
	ControlDone  bool
	ControlOK    bool
	BlockedAfter uint64 // first failed node id, 0 if none
}

func NewPlanner() *Planner {
	return &Planner{
		Failed:  map[uint64]error{},
		Updated: map[uint64]bool{},
	}
}

// UpdateNode records a node attempt. Callers invoke in LeafToRoot layer order.
func (p *Planner) UpdateNode(id uint64, err error) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.BlockedAfter != 0 {
		return fmt.Errorf("%w: failed node %d", ErrParentBlocked, p.BlockedAfter)
	}
	if err != nil {
		p.Failed[id] = err
		p.BlockedAfter = id
		return fmt.Errorf("%w: node %d: %v", ErrNodeFailed, id, err)
	}
	p.Updated[id] = true
	return nil
}

// CanProceedToParent is false after any node failure in a deeper/same wave.
func (p *Planner) CanProceedToParent() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.BlockedAfter == 0
}

// RunLayers updates each layer deepest-first; stops before parent layers on failure.
func (p *Planner) RunLayers(layers [][]Node, updateFn func(Node) error) error {
	for _, layer := range layers {
		if !p.CanProceedToParent() {
			return fmt.Errorf("%w: failed node %d", ErrParentBlocked, p.BlockedAfter)
		}
		for _, n := range layer {
			if err := p.UpdateNode(n.ID, updateFn(n)); err != nil {
				return err
			}
		}
	}
	return nil
}

// ControlUpdate models binary+DB pointer cutover with coupled rollback (§19.7).
type ControlUpdate struct {
	BinaryCurrent string
	BinaryNext    string
	DBCurrent     string
	DBNext        string
	BackupDB      string
	ActiveBinary  string
	ActiveDB      string
}

// PrepareCopyMigration copies live DB to a side file for migration (§19.7).
func PrepareCopyMigration(liveDB, copyPath string) error {
	b, err := os.ReadFile(liveDB)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(copyPath), 0o755); err != nil {
		return err
	}
	return os.WriteFile(copyPath, b, 0o644)
}

// ApplyControlSwitch flips binary+DB together. On failure restores both (§19.7 gate).
func (c *ControlUpdate) ApplyControlSwitch(migrateOK, healthOK bool) error {
	oldBin, oldDB := c.ActiveBinary, c.ActiveDB
	c.ActiveBinary = c.BinaryNext
	c.ActiveDB = c.DBNext
	if !migrateOK || !healthOK {
		c.ActiveBinary = oldBin
		c.ActiveDB = oldDB
		return ErrControlRollback
	}
	return nil
}

// Preconditions mirrors §19.3 checks used by the update Operation PREPARE.
type Preconditions struct {
	OpenEpoch            bool
	OpenParticipant      bool
	OverlappingFinalize  bool
	JoinOrDeleteOrUninst bool
	AllTargetsReady      bool
	ProtocolCompatible   bool
	AssetsPrestaged      bool
	DBBackupSpaceOK      bool
}

func (p Preconditions) Check() error {
	switch {
	case p.OpenEpoch, p.OpenParticipant, p.OverlappingFinalize, p.JoinOrDeleteOrUninst:
		return ErrOpenEpoch
	case !p.AllTargetsReady:
		return errors.New("update: targets not ready")
	case !p.ProtocolCompatible:
		return ErrIncompatibleProtocol
	case !p.AssetsPrestaged:
		return ErrPrestageIncomplete
	case !p.DBBackupSpaceOK:
		return errors.New("update: insufficient DB backup space")
	default:
		return nil
	}
}
