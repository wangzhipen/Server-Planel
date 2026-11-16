package blueprint

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"
)

// Filter narrows a run list.
type Filter struct {
	UserID string
	HostID string
	Status string
	Active bool // running or undoing
	Later  bool // has a step waiting for later
	Limit  int
}

func (f Filter) keep(run Run) bool {
	switch {
	case f.UserID != "" && run.UserID != f.UserID,
		f.HostID != "" && run.HostID != f.HostID,
		f.Status != "" && run.Status != f.Status,
		f.Active && !run.Active(),
		f.Later && run.Pending() == 0:
		return false
	}
	return true
}

func (f Filter) limit(runs []Run) []Run {
	sort.Slice(runs, func(i, j int) bool { return runs[i].CreatedAt.After(runs[j].CreatedAt) })
	limit := f.Limit
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	if len(runs) > limit {
		runs = runs[:limit]
	}
	return runs
}

// Store keeps the runs.
type Store interface {
	Save(ctx context.Context, run Run) error
	Get(ctx context.Context, id string) (Run, error)
	List(ctx context.Context, filter Filter) ([]Run, error)
}

// MemoryStore is for tests.
type MemoryStore struct {
	mu   sync.Mutex
	runs map[string]Run
}

func NewMemoryStore() *MemoryStore { return &MemoryStore{runs: map[string]Run{}} }

func copyRun(run Run) Run {
	raw, _ := json.Marshal(run)
	var out Run
	_ = json.Unmarshal(raw, &out)
	return out
}

func (m *MemoryStore) Save(_ context.Context, run Run) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.runs[run.ID] = copyRun(run)
	return nil
}

func (m *MemoryStore) Get(_ context.Context, id string) (Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	run, ok := m.runs[id]
	if !ok {
		return Run{}, ErrRunNotFound
	}
	return copyRun(run), nil
}

func (m *MemoryStore) List(_ context.Context, filter Filter) ([]Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Run{}
	for _, run := range m.runs {
		if filter.keep(run) {
			out = append(out, copyRun(run))
		}
	}
	return filter.limit(out), nil
}

// SQLStore keeps the runs in the panel database (table also in
// internal/migration/postgres_schema.sql). The run is a JSON document; the
// columns are what lists filter on.
type SQLStore struct {
	db    *sql.DB
	mu    sync.Mutex
	ready bool
}

func NewSQLStore(db *sql.DB) *SQLStore { return &SQLStore{db: db} }

func stamp(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05.000000000Z") }

func (s *SQLStore) ensure(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ready {
		return nil
	}
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS blueprint_runs (id TEXT PRIMARY KEY, blueprint TEXT NOT NULL, host_id TEXT NOT NULL, user_id TEXT NOT NULL, status TEXT NOT NULL, pending INTEGER NOT NULL DEFAULT 0, data TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS blueprint_runs_host ON blueprint_runs(host_id, created_at)`,
		`CREATE INDEX IF NOT EXISTS blueprint_runs_status ON blueprint_runs(status)`,
	} {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	s.ready = true
	return nil
}

func (s *SQLStore) Save(ctx context.Context, run Run) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	raw, err := json.Marshal(run)
	if err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, `UPDATE blueprint_runs SET status=?, pending=?, data=?, updated_at=? WHERE id=?`, run.Status, run.Pending(), string(raw), stamp(run.UpdatedAt), run.ID)
	if err != nil {
		return err
	}
	if count, _ := result.RowsAffected(); count > 0 {
		return nil
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO blueprint_runs (id, blueprint, host_id, user_id, status, pending, data, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?,?)`, run.ID, run.Blueprint, run.HostID, run.UserID, run.Status, run.Pending(), string(raw), stamp(run.CreatedAt), stamp(run.UpdatedAt))
	return err
}

func (s *SQLStore) Get(ctx context.Context, id string) (Run, error) {
	if err := s.ensure(ctx); err != nil {
		return Run{}, err
	}
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT data FROM blueprint_runs WHERE id=?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return Run{}, ErrRunNotFound
	}
	if err != nil {
		return Run{}, err
	}
	var run Run
	if err := json.Unmarshal([]byte(raw), &run); err != nil {
		return Run{}, err
	}
	return run, nil
}

func (s *SQLStore) List(ctx context.Context, filter Filter) ([]Run, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	query, args := `SELECT data FROM blueprint_runs WHERE 1=1`, []any{}
	if filter.UserID != "" {
		query, args = query+` AND user_id=?`, append(args, filter.UserID)
	}
	if filter.HostID != "" {
		query, args = query+` AND host_id=?`, append(args, filter.HostID)
	}
	if filter.Status != "" {
		query, args = query+` AND status=?`, append(args, filter.Status)
	}
	if filter.Active {
		query += ` AND status IN ('running','undoing')`
	}
	if filter.Later {
		query += ` AND pending > 0`
	}
	query += ` ORDER BY created_at DESC LIMIT 500`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var run Run
		if json.Unmarshal([]byte(raw), &run) == nil && filter.keep(run) {
			out = append(out, run)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return filter.limit(out), nil
}
