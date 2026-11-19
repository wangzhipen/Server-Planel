package guard

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"time"
)

// Store keeps guard settings, directories and snapshot records in the panel
// database.
type Store struct {
	DB *sql.DB

	mu    sync.Mutex
	ready bool
}

var schema = []string{
	`CREATE TABLE IF NOT EXISTS guard_hosts (host_id TEXT PRIMARY KEY, enabled INTEGER NOT NULL DEFAULT 1, auditd INTEGER NOT NULL DEFAULT 0, discovered INTEGER NOT NULL DEFAULT 0, auditd_error TEXT NOT NULL DEFAULT '', updated_at TEXT NOT NULL DEFAULT '')`,
	`CREATE TABLE IF NOT EXISTS guard_dirs (host_id TEXT NOT NULL, path TEXT NOT NULL, text_only INTEGER NOT NULL DEFAULT 0, is_default INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL DEFAULT '', last_snapshot TEXT NOT NULL DEFAULT '', last_check TEXT NOT NULL DEFAULT '', files BIGINT NOT NULL DEFAULT 0, bytes BIGINT NOT NULL DEFAULT 0, error TEXT NOT NULL DEFAULT '', PRIMARY KEY (host_id, path))`,
	`CREATE TABLE IF NOT EXISTS guard_snapshots (host_id TEXT NOT NULL, path TEXT NOT NULL, stamp TEXT NOT NULL, at TEXT NOT NULL, files BIGINT NOT NULL DEFAULT 0, bytes BIGINT NOT NULL DEFAULT 0, PRIMARY KEY (host_id, path, stamp))`,
}

const timeLayout = "2006-01-02T15:04:05.000000000Z"

func fmtTime(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format(timeLayout)
}

func parseTime(text string) time.Time {
	at, err := time.Parse(timeLayout, text)
	if err != nil {
		return time.Time{}
	}
	return at
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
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

// Host returns a host's settings; found is false before the panel first
// looked at the host.
func (s *Store) Host(ctx context.Context, hostID string) (Host, bool, error) {
	if err := s.ensure(ctx); err != nil {
		return Host{}, false, err
	}
	item := Host{HostID: hostID, Enabled: true}
	var enabled, auditd, discovered int
	var updated string
	err := s.DB.QueryRowContext(ctx, `SELECT enabled, auditd, discovered, auditd_error, updated_at FROM guard_hosts WHERE host_id = ?`, hostID).Scan(&enabled, &auditd, &discovered, &item.AuditdError, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return item, false, nil
	}
	if err != nil {
		return Host{}, false, err
	}
	item.Enabled, item.Auditd, item.Discovered, item.UpdatedAt = enabled == 1, auditd == 1, discovered == 1, parseTime(updated)
	return item, true, nil
}

// SaveHost writes a host's settings.
func (s *Store) SaveHost(ctx context.Context, item Host) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO guard_hosts (host_id, enabled, auditd, discovered, auditd_error, updated_at) VALUES (?,?,?,?,?,?)
ON CONFLICT (host_id) DO UPDATE SET enabled = excluded.enabled, auditd = excluded.auditd, discovered = excluded.discovered, auditd_error = excluded.auditd_error, updated_at = excluded.updated_at`,
		item.HostID, boolInt(item.Enabled), boolInt(item.Auditd), boolInt(item.Discovered), clip(item.AuditdError, 500), fmtTime(item.UpdatedAt))
	return err
}

const dirColumns = `host_id, path, text_only, is_default, created_at, last_snapshot, last_check, files, bytes, error`

func scanDir(row interface{ Scan(...any) error }) (Dir, error) {
	var item Dir
	var textOnly, isDefault int
	var created, snapshot, check string
	if err := row.Scan(&item.HostID, &item.Path, &textOnly, &isDefault, &created, &snapshot, &check, &item.Files, &item.Bytes, &item.Error); err != nil {
		return Dir{}, err
	}
	item.TextOnly, item.Default = textOnly == 1, isDefault == 1
	item.CreatedAt, item.LastSnapshot, item.LastCheck = parseTime(created), parseTime(snapshot), parseTime(check)
	return item, nil
}

// Dirs lists a host's guarded directories.
func (s *Store) Dirs(ctx context.Context, hostID string) ([]Dir, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+dirColumns+` FROM guard_dirs WHERE host_id = ? ORDER BY path`, hostID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Dir{}
	for rows.Next() {
		item, err := scanDir(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// AddDir adds a directory (an existing one keeps its state).
func (s *Store) AddDir(ctx context.Context, item Dir) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO guard_dirs (`+dirColumns+`) VALUES (?,?,?,?,?,?,?,?,?,?)
ON CONFLICT (host_id, path) DO UPDATE SET text_only = excluded.text_only`,
		item.HostID, item.Path, boolInt(item.TextOnly), boolInt(item.Default), fmtTime(item.CreatedAt), "", "", 0, 0, "")
	return err
}

// SaveDir writes a directory's state after a snapshot or check.
func (s *Store) SaveDir(ctx context.Context, item Dir) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE guard_dirs SET last_snapshot = ?, last_check = ?, files = ?, bytes = ?, error = ? WHERE host_id = ? AND path = ?`,
		fmtTime(item.LastSnapshot), fmtTime(item.LastCheck), item.Files, item.Bytes, clip(item.Error, 500), item.HostID, item.Path)
	return err
}

// RemoveDir stops guarding a directory and forgets its snapshot records.
func (s *Store) RemoveDir(ctx context.Context, hostID, dir string) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM guard_dirs WHERE host_id = ? AND path = ?`, hostID, dir); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, `DELETE FROM guard_snapshots WHERE host_id = ? AND path = ?`, hostID, dir)
	return err
}

// Snapshots lists a host's snapshots (one directory's when dir is set),
// newest first.
func (s *Store) Snapshots(ctx context.Context, hostID, dir string) ([]Snapshot, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	query, args := `SELECT host_id, path, stamp, at, files, bytes FROM guard_snapshots WHERE host_id = ?`, []any{hostID}
	if dir != "" {
		query += ` AND path = ?`
		args = append(args, dir)
	}
	rows, err := s.DB.QueryContext(ctx, query+` ORDER BY at DESC LIMIT 2000`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Snapshot{}
	for rows.Next() {
		var item Snapshot
		var at string
		if err := rows.Scan(&item.HostID, &item.Path, &item.Stamp, &at, &item.Files, &item.Bytes); err != nil {
			return nil, err
		}
		item.At = parseTime(at)
		out = append(out, item)
	}
	return out, rows.Err()
}

// AddSnapshot records a snapshot.
func (s *Store) AddSnapshot(ctx context.Context, item Snapshot) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO guard_snapshots (host_id, path, stamp, at, files, bytes) VALUES (?,?,?,?,?,?)
ON CONFLICT (host_id, path, stamp) DO UPDATE SET files = excluded.files, bytes = excluded.bytes`,
		item.HostID, item.Path, item.Stamp, fmtTime(item.At), item.Files, item.Bytes)
	return err
}

// RemoveSnapshots forgets snapshots the host no longer has.
func (s *Store) RemoveSnapshots(ctx context.Context, hostID, dir string, stamps []string) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	for _, stamp := range stamps {
		if _, err := s.DB.ExecContext(ctx, `DELETE FROM guard_snapshots WHERE host_id = ? AND path = ? AND stamp = ?`, hostID, dir, stamp); err != nil {
			return err
		}
	}
	return nil
}

func clip(text string, limit int) string {
	text = strings.ToValidUTF8(strings.TrimSpace(text), "")
	if len(text) > limit {
		text = strings.ToValidUTF8(text[:limit], "")
	}
	return text
}
