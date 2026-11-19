package dbpitr

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"
)

// Store keeps settings, base backup records and restores in the panel
// database as JSON rows.
type Store struct {
	DB *sql.DB

	mu    sync.Mutex
	ready bool
}

var schema = []string{
	`CREATE TABLE IF NOT EXISTS pitr_configs (host_id TEXT NOT NULL, engine TEXT NOT NULL, data TEXT NOT NULL, updated_at TEXT NOT NULL DEFAULT '', PRIMARY KEY (host_id, engine))`,
	`CREATE TABLE IF NOT EXISTS pitr_bases (host_id TEXT NOT NULL, engine TEXT NOT NULL, stamp TEXT NOT NULL, data TEXT NOT NULL, PRIMARY KEY (host_id, engine, stamp))`,
	`CREATE TABLE IF NOT EXISTS pitr_restores (id TEXT PRIMARY KEY, host_id TEXT NOT NULL, state TEXT NOT NULL, started_at TEXT NOT NULL, data TEXT NOT NULL)`,
}

const timeLayout = "2006-01-02T15:04:05.000000000Z"

// stored is a Config with the fields the page never sees.
type stored struct {
	Config
	CredentialID string `json:"credentialId"`
	OwnerID      string `json:"ownerId"`
	OwnerRole    string `json:"ownerRole"`
	Cursor       string `json:"cursor"`
}

func (s *Store) ensure(ctx context.Context) error {
	if s == nil || s.DB == nil {
		return ErrUnavailable
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ready {
		return nil
	}
	for _, statement := range schema {
		if _, err := s.DB.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	s.ready = true
	return nil
}

// Config returns a setting; found is false when it was never turned on.
func (s *Store) Config(ctx context.Context, hostID, engine string) (Config, bool, error) {
	if err := s.ensure(ctx); err != nil {
		return Config{}, false, err
	}
	var raw string
	err := s.DB.QueryRowContext(ctx, `SELECT data FROM pitr_configs WHERE host_id = ? AND engine = ?`, hostID, engine).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return Config{HostID: hostID, Engine: engine}, false, nil
	}
	if err != nil {
		return Config{}, false, err
	}
	return decodeConfig(raw), true, nil
}

func decodeConfig(raw string) Config {
	var item stored
	_ = json.Unmarshal([]byte(raw), &item)
	config := item.Config
	config.CredentialID, config.OwnerID, config.OwnerRole, config.Cursor = item.CredentialID, item.OwnerID, item.OwnerRole, item.Cursor
	return config
}

// SaveConfig writes a setting.
func (s *Store) SaveConfig(ctx context.Context, config Config) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	data, err := json.Marshal(stored{Config: config, CredentialID: config.CredentialID, OwnerID: config.OwnerID, OwnerRole: config.OwnerRole, Cursor: config.Cursor})
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO pitr_configs (host_id, engine, data, updated_at) VALUES (?,?,?,?)
ON CONFLICT (host_id, engine) DO UPDATE SET data = excluded.data, updated_at = excluded.updated_at`,
		config.HostID, config.Engine, string(data), config.UpdatedAt.UTC().Format(timeLayout))
	return err
}

// Enabled lists the settings that are on.
func (s *Store) Enabled(ctx context.Context) ([]Config, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT data FROM pitr_configs ORDER BY host_id, engine`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Config{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if config := decodeConfig(raw); config.Enabled {
			out = append(out, config)
		}
	}
	return out, rows.Err()
}

// Bases lists a server's base backups, newest first.
func (s *Store) Bases(ctx context.Context, hostID, engine string) ([]Base, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT data FROM pitr_bases WHERE host_id = ? AND engine = ?`, hostID, engine)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Base{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var base Base
		if json.Unmarshal([]byte(raw), &base) == nil {
			out = append(out, base)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out, rows.Err()
}

// AddBase records a base backup.
func (s *Store) AddBase(ctx context.Context, base Base) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	data, err := json.Marshal(base)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO pitr_bases (host_id, engine, stamp, data) VALUES (?,?,?,?)
ON CONFLICT (host_id, engine, stamp) DO UPDATE SET data = excluded.data`, base.HostID, base.Engine, base.Stamp, string(data))
	return err
}

// RemoveBases forgets base backups (all of a server's when stamps is nil).
func (s *Store) RemoveBases(ctx context.Context, hostID, engine string, stamps []string) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	if stamps == nil {
		_, err := s.DB.ExecContext(ctx, `DELETE FROM pitr_bases WHERE host_id = ? AND engine = ?`, hostID, engine)
		return err
	}
	for _, stamp := range stamps {
		if _, err := s.DB.ExecContext(ctx, `DELETE FROM pitr_bases WHERE host_id = ? AND engine = ? AND stamp = ?`, hostID, engine, stamp); err != nil {
			return err
		}
	}
	return nil
}

// SaveRestore writes a restore.
func (s *Store) SaveRestore(ctx context.Context, restore Restore) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	data, err := json.Marshal(restore)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO pitr_restores (id, host_id, state, started_at, data) VALUES (?,?,?,?,?)
ON CONFLICT (id) DO UPDATE SET state = excluded.state, data = excluded.data`, restore.ID, restore.HostID, restore.State, restore.StartedAt.UTC().Format(timeLayout), string(data))
	return err
}

// Restores lists restores, newest first: a host's (hostID set) or every
// running one (hostID empty, running true).
func (s *Store) Restores(ctx context.Context, hostID string, running bool, limit int) ([]Restore, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 20
	}
	query, args := `SELECT data FROM pitr_restores WHERE 1 = 1`, []any{}
	if hostID != "" {
		query += ` AND host_id = ?`
		args = append(args, hostID)
	}
	if running {
		query += ` AND state = ?`
		args = append(args, RestoreRunning)
	}
	query += ` ORDER BY started_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Restore{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var restore Restore
		if json.Unmarshal([]byte(raw), &restore) == nil {
			out = append(out, restore)
		}
	}
	return out, rows.Err()
}

func stampOf(at time.Time) string { return at.UTC().Format(StampLayout) }
