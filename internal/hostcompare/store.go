package hostcompare

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

// GroupCheck is a group's "should look alike" setting and its last result.
type GroupCheck struct {
	GroupID   string     `json:"groupId"`
	Enabled   bool       `json:"enabled"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
	Hosts     int        `json:"hosts"`
	Outliers  []Outlier  `json:"outliers"`
	Error     string     `json:"error,omitempty"`
}

// Store keeps the group checks.
type Store interface {
	Get(ctx context.Context, groupID string) (GroupCheck, error)
	List(ctx context.Context) ([]GroupCheck, error)
	SetEnabled(ctx context.Context, groupID string, enabled bool) (GroupCheck, error)
	SaveResult(ctx context.Context, check GroupCheck) error
}

// SQLStore keeps the checks in one table, made on first use.
type SQLStore struct {
	db    *sql.DB
	mu    sync.Mutex
	ready bool
}

func NewSQLStore(db *sql.DB) *SQLStore { return &SQLStore{db: db} }

func (s *SQLStore) ensure(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ready {
		return nil
	}
	if s.db == nil {
		return errors.New("group consistency store is unavailable")
	}
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS host_group_consistency (group_id TEXT PRIMARY KEY, enabled INTEGER NOT NULL DEFAULT 0, checked_at TEXT NOT NULL DEFAULT '', result TEXT NOT NULL DEFAULT '', updated_at TEXT NOT NULL)`); err != nil {
		return err
	}
	s.ready = true
	return nil
}

type storedResult struct {
	Hosts    int       `json:"hosts"`
	Outliers []Outlier `json:"outliers"`
	Error    string    `json:"error,omitempty"`
}

func scanCheck(groupID string, enabled int, checkedAt, result string) GroupCheck {
	check := GroupCheck{GroupID: groupID, Enabled: enabled != 0, Outliers: []Outlier{}}
	if at, err := time.Parse(time.RFC3339Nano, checkedAt); err == nil {
		check.CheckedAt = &at
	}
	var stored storedResult
	if result != "" && json.Unmarshal([]byte(result), &stored) == nil {
		check.Hosts, check.Error = stored.Hosts, stored.Error
		if stored.Outliers != nil {
			check.Outliers = stored.Outliers
		}
	}
	return check
}

func (s *SQLStore) Get(ctx context.Context, groupID string) (GroupCheck, error) {
	if err := s.ensure(ctx); err != nil {
		return GroupCheck{}, err
	}
	var enabled int
	var checkedAt, result string
	err := s.db.QueryRowContext(ctx, `SELECT enabled, checked_at, result FROM host_group_consistency WHERE group_id=?`, groupID).Scan(&enabled, &checkedAt, &result)
	if errors.Is(err, sql.ErrNoRows) {
		return GroupCheck{GroupID: groupID, Outliers: []Outlier{}}, nil
	}
	if err != nil {
		return GroupCheck{}, err
	}
	return scanCheck(groupID, enabled, checkedAt, result), nil
}

func (s *SQLStore) List(ctx context.Context) ([]GroupCheck, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT group_id, enabled, checked_at, result FROM host_group_consistency ORDER BY group_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GroupCheck{}
	for rows.Next() {
		var groupID, checkedAt, result string
		var enabled int
		if err := rows.Scan(&groupID, &enabled, &checkedAt, &result); err != nil {
			return nil, err
		}
		out = append(out, scanCheck(groupID, enabled, checkedAt, result))
	}
	return out, rows.Err()
}

func (s *SQLStore) SetEnabled(ctx context.Context, groupID string, enabled bool) (GroupCheck, error) {
	if err := s.ensure(ctx); err != nil {
		return GroupCheck{}, err
	}
	flag := 0
	if enabled {
		flag = 1
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	result, err := s.db.ExecContext(ctx, `UPDATE host_group_consistency SET enabled=?, updated_at=? WHERE group_id=?`, flag, now, groupID)
	if err != nil {
		return GroupCheck{}, err
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO host_group_consistency (group_id, enabled, checked_at, result, updated_at) VALUES (?,?,?,?,?)`, groupID, flag, "", "", now); err != nil {
			return GroupCheck{}, err
		}
	}
	return s.Get(ctx, groupID)
}

func (s *SQLStore) SaveResult(ctx context.Context, check GroupCheck) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	data, err := json.Marshal(storedResult{Hosts: check.Hosts, Outliers: check.Outliers, Error: check.Error})
	if err != nil {
		return err
	}
	at := time.Now().UTC()
	if check.CheckedAt != nil {
		at = check.CheckedAt.UTC()
	}
	_, err = s.db.ExecContext(ctx, `UPDATE host_group_consistency SET checked_at=?, result=?, updated_at=? WHERE group_id=?`, at.Format(time.RFC3339Nano), string(data), time.Now().UTC().Format(time.RFC3339Nano), check.GroupID)
	return err
}

// Forget removes a deleted group's check.
func (s *SQLStore) Forget(ctx context.Context, groupID string) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM host_group_consistency WHERE group_id=?`, groupID)
	return err
}

// Due reports whether an enabled check should run again: never run, or
// last run a day or more ago.
func Due(check GroupCheck, now time.Time) bool {
	return check.Enabled && (check.CheckedAt == nil || now.Sub(*check.CheckedAt) >= 24*time.Hour)
}
