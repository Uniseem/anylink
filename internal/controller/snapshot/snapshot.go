// Package snapshot manages ActiveSnapshot revision and epoch 0 bootstrap (T08 / §13.1 / §13.4.3).
package snapshot

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"anylink/internal/storage/sqlite"
)

// ActiveSnapshot is the committed global formal state (§13.1).
type ActiveSnapshot struct {
	Revision      uint64            `json:"revision"`
	NetworkID     string            `json:"network_id"`
	OverlayCIDR   string            `json:"overlay_cidr"`
	TransportCIDR string            `json:"transport_cidr"`
	OverlayMTU    int               `json:"overlay_mtu"`
	ControllerID  uint64            `json:"controller_node_id"`
	Nodes         []NodeRef         `json:"nodes"`
	Links         []LinkRef         `json:"links"`
	Policies      []PolicyRef       `json:"policies"`
	Hash          string            `json:"hash"`
}

type NodeRef struct {
	ID            uint64 `json:"id"`
	OverlayIP     string `json:"overlay_ip"`
	TransportIP   string `json:"transport_ip"`
	ConfigVersion uint64 `json:"config_version"`
}

type LinkRef struct {
	ID              uint64 `json:"link_id"`
	ListenerNodeID  uint64 `json:"listener_node_id"`
	InitiatorNodeID uint64 `json:"initiator_node_id"`
	Kind            string `json:"kind"`
}

type PolicyRef struct {
	ID           uint64 `json:"id"`
	AnchorNodeID uint64 `json:"anchor_node_id"`
	ViaLinkID    uint64 `json:"via_link_id"`
}

// Store persists snapshot revision in settings and epochs table.
type Store struct {
	DB *sqlite.DB
}

const (
	settingRevision = "active_snapshot_revision"
	settingNetwork  = "network_id"
)

// InitializeNetwork creates epoch 0 finalized and empty ActiveSnapshot revision 0 (§13.4.3).
func (s *Store) InitializeNetwork(networkID, overlayCIDR, transportCIDR string, overlayMTU int, controller NodeRef) error {
	if networkID == "" || overlayCIDR == "" || transportCIDR == "" {
		return errors.New("snapshot: missing network params")
	}
	if overlayMTU <= 0 {
		overlayMTU = 1280
	}
	snap := ActiveSnapshot{
		Revision:      0,
		NetworkID:     networkID,
		OverlayCIDR:   overlayCIDR,
		TransportCIDR: transportCIDR,
		OverlayMTU:    overlayMTU,
		ControllerID:  controller.ID,
		Nodes:         []NodeRef{controller},
		Links:         []LinkRef{},
		Policies:      []PolicyRef{},
	}
	snap.Hash = HashSnapshot(snap)
	newJSON, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	tx, err := s.DB.SQL.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var existing int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM epochs WHERE epoch=0`).Scan(&existing); err != nil {
		return err
	}
	if existing > 0 {
		return errors.New("snapshot: epoch 0 already exists")
	}

	changeset := `{"type":"InitializeNetwork"}`
	if _, err := tx.Exec(`INSERT INTO epochs(
		epoch,state,base_revision,committed_revision,changeset_json,old_snapshot_json,new_snapshot_json,
		activation_order_json,rollback_order_json,current_index,created_at,updated_at
	) VALUES(0,'finalized',0,0,?,?,?,'[]','[]',0,?,?)`,
		changeset, `{}`, string(newJSON), now, now); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO settings(key,value) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, settingRevision, "0"); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO settings(key,value) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, settingNetwork, networkID); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO settings(key,value) VALUES('active_snapshot_json',?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, string(newJSON)); err != nil {
		return err
	}
	if err := ValidateDatabaseInvariants(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// LoadActive returns the durable ActiveSnapshot.
func (s *Store) LoadActive() (*ActiveSnapshot, error) {
	var raw string
	err := s.DB.SQL.QueryRow(`SELECT value FROM settings WHERE key='active_snapshot_json'`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errors.New("snapshot: not initialized")
	}
	if err != nil {
		return nil, err
	}
	var snap ActiveSnapshot
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		return nil, err
	}
	return &snap, nil
}

// CommitRevision replaces ActiveSnapshot if base matches (optimistic concurrency).
func (s *Store) CommitRevision(base uint64, next ActiveSnapshot) error {
	tx, err := s.DB.SQL.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var cur uint64
	if err := tx.QueryRow(`SELECT CAST(value AS INTEGER) FROM settings WHERE key=?`, settingRevision).Scan(&cur); err != nil {
		return err
	}
	if cur != base {
		return fmt.Errorf("snapshot: revision conflict: base=%d current=%d", base, cur)
	}
	if next.Revision != base+1 {
		return fmt.Errorf("snapshot: next revision must be %d", base+1)
	}
	next.Hash = HashSnapshot(next)
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE settings SET value=? WHERE key=?`, fmt.Sprintf("%d", next.Revision), settingRevision); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE settings SET value=? WHERE key='active_snapshot_json'`, string(raw)); err != nil {
		return err
	}
	if err := ValidateDatabaseInvariants(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// HashSnapshot hashes snapshot without the Hash field.
func HashSnapshot(s ActiveSnapshot) string {
	cp := s
	cp.Hash = ""
	b, _ := json.Marshal(cp)
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// ValidateDatabaseInvariants checks cross-table rules available at T08 (§17.3 subset).
func ValidateDatabaseInvariants(tx *sql.Tx) error {
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM epochs WHERE epoch=0 AND state='finalized'`).Scan(&n); err != nil {
		return err
	}
	if n != 1 {
		return errors.New("invariant: epoch 0 must exist and be finalized")
	}
	var ver string
	if err := tx.QueryRow(`SELECT value FROM settings WHERE key='schema_version'`).Scan(&ver); err != nil {
		return fmt.Errorf("invariant: schema_version: %w", err)
	}
	if ver != fmt.Sprintf("%d", sqlite.SchemaVersion) {
		return fmt.Errorf("invariant: schema_version=%s", ver)
	}
	// Control nodes: parent/link null; non-control active: both non-null.
	rows, err := tx.Query(`SELECT id, control_parent_id, control_link_id, lifecycle_state FROM nodes`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id uint64
		var parent, link sql.NullInt64
		var state string
		if err := rows.Scan(&id, &parent, &link, &state); err != nil {
			return err
		}
		if state != "active" {
			continue
		}
		// Without a marked controller flag, treat NULL parent as controller.
		if !parent.Valid && !link.Valid {
			continue
		}
		if parent.Valid && link.Valid {
			if parent.Int64 == int64(id) {
				return fmt.Errorf("invariant: node %d parent self", id)
			}
			continue
		}
		return fmt.Errorf("invariant: active node %d parent/link must both be set or both null", id)
	}
	return rows.Err()
}
