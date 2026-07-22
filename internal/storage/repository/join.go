package repository

import (
	"context"
	"database/sql"
	"fmt"
	"net/netip"
	"strconv"
	"time"

	"github.com/FengYuchen1314/anylink/internal/domain"
)

const (
	settingNetworkID     = "network_id"
	settingTransportCIDR = "transport_pool_cidr"
	settingTransportNext = "transport_next_host"
	defaultTransportCIDR = "100.127.0.0/16"
)

// JoinTokenRow is a persisted join token (hash only, §22).
type JoinTokenRow struct {
	ID            string
	TokenHash     string
	Nonce         string
	ExpiresAt     time.Time
	State         string
	ClaimedNodeID string
	ClaimedAt     *time.Time
	CreatedAt     time.Time
}

// InitControllerSettings seeds network_id and transport pool on first init.
func (s *Store) InitControllerSettings(ctx context.Context, tx *sql.Tx, networkID string) error {
	pairs := [][2]string{
		{settingNetworkID, networkID},
		{settingTransportCIDR, defaultTransportCIDR},
		{settingTransportNext, "1"},
	}
	for _, p := range pairs {
		if _, err := exec(ctx, tx, s.DB, `INSERT OR IGNORE INTO controller_settings(key,value) VALUES (?,?)`, p[0], p[1]); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) GetSetting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM controller_settings WHERE key=?`, key).Scan(&v)
	return v, err
}

// InsertJoinToken stores a pending token.
func (s *Store) InsertJoinToken(ctx context.Context, tx *sql.Tx, row JoinTokenRow) error {
	_, err := exec(ctx, tx, s.DB, `INSERT INTO join_tokens (
		id, token_hash, nonce, expires_at, state, created_at
	) VALUES (?,?,?,?,?,?)`,
		row.ID, row.TokenHash, row.Nonce,
		row.ExpiresAt.UTC().Format(time.RFC3339), row.State,
		row.CreatedAt.UTC().Format(time.RFC3339))
	return err
}

// ClaimJoinToken validates hash, expiry, and one-time use; returns row.
func (s *Store) ClaimJoinToken(ctx context.Context, tx *sql.Tx, tokenHash string, now time.Time) (*JoinTokenRow, error) {
	var row JoinTokenRow
	var exp, created string
	var claimed sql.NullString
	var claimedAt sql.NullString
	q := `SELECT id, token_hash, nonce, expires_at, state, claimed_node_id, claimed_at, created_at
		FROM join_tokens WHERE token_hash=?`
	db := s.DB
	if tx != nil {
		err := tx.QueryRowContext(ctx, q, tokenHash).Scan(
			&row.ID, &row.TokenHash, &row.Nonce, &exp, &row.State, &claimed, &claimedAt, &created)
		if err != nil {
			return nil, err
		}
	} else {
		if err := db.QueryRowContext(ctx, q, tokenHash).Scan(
			&row.ID, &row.TokenHash, &row.Nonce, &exp, &row.State, &claimed, &claimedAt, &created); err != nil {
			return nil, err
		}
	}
	texp, err := time.Parse(time.RFC3339, exp)
	if err != nil {
		return nil, err
	}
	if now.After(texp) {
		return nil, fmt.Errorf("join: token expired")
	}
	if row.State != "pending" {
		return nil, fmt.Errorf("join: token already claimed")
	}
	row.ExpiresAt = texp
	row.CreatedAt, _ = time.Parse(time.RFC3339, created)
	if claimed.Valid {
		row.ClaimedNodeID = claimed.String
	}
	return &row, nil
}

// MarkJoinTokenClaimed updates token after successful registration.
// Only one concurrent claim can succeed (state must still be pending).
func (s *Store) MarkJoinTokenClaimed(ctx context.Context, tx *sql.Tx, tokenID, nodeID string, at time.Time) error {
	res, err := exec(ctx, tx, s.DB, `UPDATE join_tokens SET state='claimed', claimed_node_id=?, claimed_at=? WHERE id=? AND state='pending'`,
		nodeID, at.UTC().Format(time.RFC3339), tokenID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("join: token already claimed")
	}
	return nil
}

// AllocateTransport assigns the next permanent transport /32 (§5.1).
func (s *Store) AllocateTransport(ctx context.Context, tx *sql.Tx) (string, error) {
	run := func(qtx *sql.Tx) (string, error) {
		var cidr, nextStr string
		if err := qtx.QueryRowContext(ctx, `SELECT value FROM controller_settings WHERE key=?`, settingTransportCIDR).Scan(&cidr); err != nil {
			return "", err
		}
		if err := qtx.QueryRowContext(ctx, `SELECT value FROM controller_settings WHERE key=?`, settingTransportNext).Scan(&nextStr); err != nil {
			return "", err
		}
		prefix, err := netip.ParsePrefix(cidr)
		if err != nil {
			return "", err
		}
		next, _ := strconv.Atoi(nextStr)
		if next <= 0 || next > 0xffffff {
			return "", fmt.Errorf("transport pool exhausted")
		}
		base := prefix.Addr().As4()
		n := uint32(base[0])<<24 | uint32(base[1])<<16 | uint32(base[2])<<8 | uint32(base[3])
		n += uint32(next)
		addr := netip.AddrFrom4([4]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)})
		if !prefix.Contains(addr) {
			return "", fmt.Errorf("transport pool exhausted")
		}
		if _, err := qtx.ExecContext(ctx, `UPDATE controller_settings SET value=? WHERE key=?`, strconv.Itoa(next+1), settingTransportNext); err != nil {
			return "", err
		}
		return addr.String() + "/32", nil
	}
	if tx != nil {
		return run(tx)
	}
	t, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	ip, err := run(t)
	if err != nil {
		_ = t.Rollback()
		return "", err
	}
	return ip, t.Commit()
}

// RegisterNodeInput is agent registration (§7.3).
type RegisterNodeInput struct {
	NodeID       domain.NodeID
	Name         string
	TransportIP  string
	WGPublicKey  string
	WGListenPort uint16
	State        domain.NodeState
	Now          time.Time
}

// RegisterNode inserts node and marks token claimed in one transaction.
// Concurrent duplicate claims fail on MarkJoinTokenClaimed and roll back the insert.
func (s *Store) RegisterNode(ctx context.Context, in RegisterNodeInput, tokenID string) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		transport := in.TransportIP
		if transport == "" {
			ip, err := s.AllocateTransport(ctx, tx)
			if err != nil {
				return err
			}
			transport = ip
		}
		n := domain.Node{
			ID: in.NodeID, Name: in.Name, TransportIP: transport,
			WGPublicKey: in.WGPublicKey, WGListenPort: in.WGListenPort,
			State: in.State, CreatedAt: in.Now,
		}
		if err := s.InsertNode(ctx, tx, n); err != nil {
			return err
		}
		return s.MarkJoinTokenClaimed(ctx, tx, tokenID, string(in.NodeID), in.Now)
	})
}
