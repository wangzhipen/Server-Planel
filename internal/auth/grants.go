package auth

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// RoleUser is a regular user: it sees and works on the hosts granted to it,
// never beyond "operate" (see hosts.RoleCap).
const RoleUser = "user"

// Grant levels stored on host and host-group grants.
var grantLevels = map[string]bool{"view": true, "operate": true, "manage": true}

// HostGrant is one host a user may use, at a level, optionally until a time.
type HostGrant struct {
	HostID    string `json:"hostId"`
	Level     string `json:"level"`
	ExpiresAt string `json:"expiresAt,omitempty"`
	Expired   bool   `json:"expired,omitempty"`
}

// GroupGrant is the same for every host in a host group.
type GroupGrant struct {
	GroupID   string `json:"groupId"`
	Level     string `json:"level"`
	ExpiresAt string `json:"expiresAt,omitempty"`
	Expired   bool   `json:"expired,omitempty"`
}

type grantStore interface {
	hostGrants(ctx context.Context, userID string) ([]HostGrant, error)
	setHostGrant(ctx context.Context, userID string, grant HostGrant) error
	groupGrants(ctx context.Context, userID string) ([]GroupGrant, error)
	setGroupGrants(ctx context.Context, userID string, grants []GroupGrant) error
}

func (s *Service) grants() (grantStore, error) {
	if s == nil {
		return nil, ErrUnavailable
	}
	store, ok := s.store.(grantStore)
	if !ok {
		return nil, ErrUnavailable
	}
	return store, nil
}

// normalizeGrant checks the level and the expiry ("" = never; RFC 3339 or a
// date, which means the end of that day).
func normalizeGrant(level, expires string) (string, string, error) {
	level = strings.ToLower(strings.TrimSpace(level))
	if level == "" {
		level = "operate"
	}
	if !grantLevels[level] {
		return "", "", fmt.Errorf("%w: level must be view, operate or manage", ErrInvalidUserInput)
	}
	expires = strings.TrimSpace(expires)
	if expires == "" {
		return level, "", nil
	}
	at, err := time.Parse(time.RFC3339, expires)
	if err != nil {
		day, dayErr := time.ParseInLocation("2006-01-02", expires, time.Local)
		if dayErr != nil {
			return "", "", fmt.Errorf("%w: expiresAt must be a date or an RFC 3339 time", ErrInvalidUserInput)
		}
		at = day.Add(24*time.Hour - time.Second)
	}
	return level, at.UTC().Format(time.RFC3339), nil
}

// HostGrants lists a user's direct host grants with their levels.
func (s *Service) HostGrants(ctx context.Context, userID string) ([]HostGrant, error) {
	store, err := s.grants()
	if err != nil {
		return nil, err
	}
	return store.hostGrants(ctx, userID)
}

// SetHostGrant grants (or changes) a host at a level and optional expiry.
func (s *Service) SetHostGrant(ctx context.Context, userID, hostID, level, expires string) (HostGrant, error) {
	store, err := s.grants()
	if err != nil {
		return HostGrant{}, err
	}
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return HostGrant{}, fmt.Errorf("%w: hostId required", ErrInvalidUserInput)
	}
	level, expires, err = normalizeGrant(level, expires)
	if err != nil {
		return HostGrant{}, err
	}
	grant := HostGrant{HostID: hostID, Level: level, ExpiresAt: expires}
	return grant, store.setHostGrant(ctx, userID, grant)
}

// GroupGrants lists a user's host-group grants with their levels.
func (s *Service) GroupGrants(ctx context.Context, userID string) ([]GroupGrant, error) {
	store, err := s.grants()
	if err != nil {
		return nil, err
	}
	return store.groupGrants(ctx, userID)
}

// SetGroupGrants replaces a user's host-group grants.
func (s *Service) SetGroupGrants(ctx context.Context, userID string, grants []GroupGrant) error {
	store, err := s.grants()
	if err != nil {
		return err
	}
	if err := s.requireUser(ctx, userID); err != nil {
		return err
	}
	seen := map[string]bool{}
	clean := []GroupGrant{}
	for _, grant := range grants {
		grant.GroupID = strings.TrimSpace(grant.GroupID)
		if grant.GroupID == "" || seen[grant.GroupID] {
			continue
		}
		seen[grant.GroupID] = true
		level, expires, err := normalizeGrant(grant.Level, grant.ExpiresAt)
		if err != nil {
			return err
		}
		clean = append(clean, GroupGrant{GroupID: grant.GroupID, Level: level, ExpiresAt: expires})
	}
	return store.setGroupGrants(ctx, userID, clean)
}

// grantTime reads expires_at as text (SQLite, the PostgreSQL compat driver)
// or as a time.
func grantTime(value any) string {
	switch typed := value.(type) {
	case time.Time:
		if typed.IsZero() {
			return ""
		}
		return typed.UTC().Format(time.RFC3339)
	case string:
		return normalizeStamp(typed)
	case []byte:
		return normalizeStamp(string(typed))
	}
	return ""
}

func normalizeStamp(value string) string {
	at := parseStamp(sql.NullString{String: value, Valid: value != ""})
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format(time.RFC3339)
}

func expired(value string) bool {
	if value == "" {
		return false
	}
	at, err := time.Parse(time.RFC3339, value)
	return err == nil && at.Before(time.Now())
}

func nullable(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func (s *sqliteStore) hostGrants(ctx context.Context, userID string) ([]HostGrant, error) {
	rows, err := s.database.QueryContext(ctx, `SELECT host_id, level, expires_at FROM user_host_permissions WHERE user_id=? ORDER BY created_at`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HostGrant{}
	for rows.Next() {
		var grant HostGrant
		var level sql.NullString
		var expires any
		if err := rows.Scan(&grant.HostID, &level, &expires); err != nil {
			return nil, err
		}
		grant.Level = level.String
		if grant.Level == "" {
			grant.Level = "operate"
		}
		grant.ExpiresAt = grantTime(expires)
		grant.Expired = expired(grant.ExpiresAt)
		out = append(out, grant)
	}
	return out, rows.Err()
}

func (s *sqliteStore) setHostGrant(ctx context.Context, userID string, grant HostGrant) error {
	var count int
	if err := s.database.QueryRowContext(ctx, `SELECT COUNT(1) FROM users WHERE id=? AND (deleted_at IS NULL OR CAST(deleted_at AS TEXT)='')`, userID).Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		return ErrUserNotFound
	}
	_, err := s.database.ExecContext(ctx, `INSERT INTO user_host_permissions (user_id, host_id, created_at, level, expires_at) VALUES (?,?,?,?,?)
ON CONFLICT (user_id, host_id) DO UPDATE SET level=excluded.level, expires_at=excluded.expires_at`, userID, grant.HostID, nowISO(), grant.Level, nullable(grant.ExpiresAt))
	return err
}

func (s *sqliteStore) groupGrants(ctx context.Context, userID string) ([]GroupGrant, error) {
	rows, err := s.database.QueryContext(ctx, `SELECT group_id, level, expires_at FROM user_host_group_permissions WHERE user_id=? ORDER BY created_at`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GroupGrant{}
	for rows.Next() {
		var grant GroupGrant
		var level sql.NullString
		var expires any
		if err := rows.Scan(&grant.GroupID, &level, &expires); err != nil {
			return nil, err
		}
		grant.Level = level.String
		if grant.Level == "" {
			grant.Level = "operate"
		}
		grant.ExpiresAt = grantTime(expires)
		grant.Expired = expired(grant.ExpiresAt)
		out = append(out, grant)
	}
	return out, rows.Err()
}

func (s *sqliteStore) setGroupGrants(ctx context.Context, userID string, grants []GroupGrant) error {
	tx, err := s.database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM users WHERE id=? AND (deleted_at IS NULL OR CAST(deleted_at AS TEXT)='')`, userID).Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		return ErrUserNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_host_group_permissions WHERE user_id=?`, userID); err != nil {
		return err
	}
	for _, grant := range grants {
		var found int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM host_groups WHERE id=?`, grant.GroupID).Scan(&found); err != nil {
			return err
		}
		if found == 0 {
			return fmt.Errorf("%w: unknown host group %s", ErrInvalidUserInput, grant.GroupID)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO user_host_group_permissions (user_id, group_id, created_at, level, expires_at) VALUES (?,?,?,?,?)`, userID, grant.GroupID, nowISO(), grant.Level, nullable(grant.ExpiresAt)); err != nil {
			return err
		}
	}
	return tx.Commit()
}
