package duty

import (
	"context"
	"database/sql"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/dbtime"
)

// State is a snoozed or dismissed item. It applies to the whole panel and
// says who did it.
type State struct {
	Key          string    `json:"key"`
	Dismissed    bool      `json:"dismissed"`
	SnoozedUntil time.Time `json:"snoozedUntil,omitzero"`
	Reason       string    `json:"reason,omitempty"`
	By           string    `json:"by"`
	At           time.Time `json:"at"`
}

// StateStore keeps item states and when each "decide" item was first seen.
type StateStore interface {
	States(ctx context.Context) ([]State, error)
	SaveState(ctx context.Context, state State) error
	// Seen records the keys not seen before at now.
	Seen(ctx context.Context, keys []string, now time.Time) error
	// LastSeen is when a new item last appeared, and when counting began.
	LastSeen(ctx context.Context) (last, started time.Time, err error)
}

// startKey marks when the panel began counting.
const startKey = "__start__"

func stamp(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05.000000000Z") }

// SQLStateStore keeps the state in the panel database (tables also in
// internal/migration/postgres_schema.sql).
type SQLStateStore struct {
	db    *sql.DB
	mu    sync.Mutex
	ready bool
}

func NewSQLStateStore(db *sql.DB) *SQLStateStore { return &SQLStateStore{db: db} }

func (s *SQLStateStore) ensure(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ready {
		return nil
	}
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS duty_item_state (item_key TEXT PRIMARY KEY, dismissed INTEGER NOT NULL DEFAULT 0, snoozed_until TEXT NOT NULL DEFAULT '', reason TEXT NOT NULL DEFAULT '', changed_by TEXT NOT NULL DEFAULT '', changed_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS duty_seen (item_key TEXT PRIMARY KEY, first_at TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS duty_seen_first ON duty_seen(first_at)`,
	} {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	s.ready = true
	return nil
}

func (s *SQLStateStore) States(ctx context.Context) ([]State, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	// States older than a quarter no longer match anything worth hiding.
	_, _ = s.db.ExecContext(ctx, `DELETE FROM duty_item_state WHERE changed_at < ?`, stamp(time.Now().Add(-90*24*time.Hour)))
	rows, err := s.db.QueryContext(ctx, `SELECT item_key, dismissed, snoozed_until, reason, changed_by, changed_at FROM duty_item_state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []State{}
	for rows.Next() {
		var state State
		var dismissed int
		var until dbtime.Time
		if err := rows.Scan(&state.Key, &dismissed, &until, &state.Reason, &state.By, dbtime.Into{Target: &state.At}); err != nil {
			return nil, err
		}
		state.Dismissed = dismissed == 1
		if until.Valid {
			state.SnoozedUntil = until.Time
		}
		out = append(out, state)
	}
	return out, rows.Err()
}

func (s *SQLStateStore) SaveState(ctx context.Context, state State) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	dismissed, until := 0, ""
	if state.Dismissed {
		dismissed = 1
	}
	if !state.SnoozedUntil.IsZero() {
		until = stamp(state.SnoozedUntil)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO duty_item_state (item_key, dismissed, snoozed_until, reason, changed_by, changed_at) VALUES (?,?,?,?,?,?)
ON CONFLICT(item_key) DO UPDATE SET dismissed=excluded.dismissed, snoozed_until=excluded.snoozed_until, reason=excluded.reason, changed_by=excluded.changed_by, changed_at=excluded.changed_at`,
		state.Key, dismissed, until, state.Reason, state.By, stamp(state.At))
	return err
}

func (s *SQLStateStore) Seen(ctx context.Context, keys []string, now time.Time) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	for _, key := range append([]string{startKey}, keys...) {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO duty_seen (item_key, first_at) VALUES (?,?) ON CONFLICT(item_key) DO NOTHING`, key, stamp(now)); err != nil {
			return err
		}
	}
	return nil
}

func (s *SQLStateStore) LastSeen(ctx context.Context) (time.Time, time.Time, error) {
	if err := s.ensure(ctx); err != nil {
		return time.Time{}, time.Time{}, err
	}
	var last, started dbtime.Time
	err := s.db.QueryRowContext(ctx, `SELECT MAX(first_at) FROM duty_seen WHERE item_key <> ?`, startKey).Scan(&last)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	err = s.db.QueryRowContext(ctx, `SELECT first_at FROM duty_seen WHERE item_key = ?`, startKey).Scan(&started)
	if err == sql.ErrNoRows {
		return last.Time, time.Time{}, nil
	}
	return last.Time, started.Time, err
}

// MemoryStateStore is for tests.
type MemoryStateStore struct {
	mu     sync.Mutex
	states map[string]State
	seen   map[string]time.Time
}

func NewMemoryStateStore() *MemoryStateStore {
	return &MemoryStateStore{states: map[string]State{}, seen: map[string]time.Time{}}
}

func (m *MemoryStateStore) States(context.Context) ([]State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []State{}
	for _, state := range m.states {
		out = append(out, state)
	}
	return out, nil
}

func (m *MemoryStateStore) SaveState(_ context.Context, state State) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.states[state.Key] = state
	return nil
}

func (m *MemoryStateStore) Seen(_ context.Context, keys []string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, key := range append([]string{startKey}, keys...) {
		if _, ok := m.seen[key]; !ok {
			m.seen[key] = now
		}
	}
	return nil
}

func (m *MemoryStateStore) LastSeen(context.Context) (time.Time, time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var last time.Time
	for key, at := range m.seen {
		if key != startKey && at.After(last) {
			last = at
		}
	}
	return last, m.seen[startKey], nil
}
