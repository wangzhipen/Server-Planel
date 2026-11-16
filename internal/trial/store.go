package trial

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

// SQLStore keeps trials in the panel database (table also in
// internal/migration/postgres_schema.sql). Times are stored as text so the
// same statements run on SQLite and PostgreSQL.
type SQLStore struct {
	db    *sql.DB
	mu    sync.Mutex
	ready bool
}

func NewSQLStore(db *sql.DB) *SQLStore { return &SQLStore{db: db} }

const trialColumns = `id, kind, host_id, cluster_id, object, actor_kind, actor_id, started_at, ends_at, state, restore_ref, baseline_from, verdict_reason, reason_en, task_id, spec, decided_at, decided_by, label`

func (s *SQLStore) ensure(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ready {
		return nil
	}
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS trials (id TEXT PRIMARY KEY, kind TEXT NOT NULL, host_id TEXT NOT NULL DEFAULT '', cluster_id TEXT NOT NULL DEFAULT '', object TEXT NOT NULL, actor_kind TEXT NOT NULL DEFAULT '', actor_id TEXT NOT NULL DEFAULT '', started_at TEXT NOT NULL, ends_at TEXT NOT NULL, state TEXT NOT NULL, restore_ref TEXT NOT NULL DEFAULT '', baseline_from TEXT NOT NULL DEFAULT '', verdict_reason TEXT NOT NULL DEFAULT '', reason_en TEXT NOT NULL DEFAULT '', task_id TEXT NOT NULL DEFAULT '', spec TEXT NOT NULL DEFAULT '{}', decided_at TEXT NOT NULL DEFAULT '', decided_by TEXT NOT NULL DEFAULT '', label TEXT NOT NULL DEFAULT '')`,
		`CREATE INDEX IF NOT EXISTS trials_host ON trials(host_id)`,
		`CREATE INDEX IF NOT EXISTS trials_state ON trials(state)`,
	} {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	s.ready = true
	return nil
}

func stamp(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format("2006-01-02T15:04:05.000000000Z")
}

func parseStamp(text string) time.Time {
	at, _ := time.Parse(time.RFC3339Nano, text)
	return at
}

func (s *SQLStore) values(trial Trial) ([]any, error) {
	spec, err := json.Marshal(trial.Spec)
	if err != nil {
		return nil, err
	}
	decided := ""
	if trial.DecidedAt != nil {
		decided = stamp(*trial.DecidedAt)
	}
	return []any{trial.ID, trial.Kind, trial.HostID, trial.ClusterID, trial.Object, trial.ActorKind, trial.ActorID, stamp(trial.StartedAt), stamp(trial.EndsAt), string(trial.State), trial.RestoreRef, stamp(trial.BaselineFrom), trial.VerdictReason, trial.ReasonEN, trial.TaskID, string(spec), decided, trial.DecidedBy, trial.Label}, nil
}

func (s *SQLStore) Create(ctx context.Context, trial Trial) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	values, err := s.values(trial)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO trials (`+trialColumns+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, values...)
	return err
}

func (s *SQLStore) Update(ctx context.Context, trial Trial) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	values, err := s.values(trial)
	if err != nil {
		return err
	}
	// Move the id to the end for the WHERE clause.
	args := append(values[1:], values[0])
	result, err := s.db.ExecContext(ctx, `UPDATE trials SET kind=?, host_id=?, cluster_id=?, object=?, actor_kind=?, actor_id=?, started_at=?, ends_at=?, state=?, restore_ref=?, baseline_from=?, verdict_reason=?, reason_en=?, task_id=?, spec=?, decided_at=?, decided_by=?, label=? WHERE id=?`, args...)
	if err != nil {
		return err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *SQLStore) Delete(ctx context.Context, id string) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM trials WHERE id=?`, id)
	return err
}

func (s *SQLStore) Get(ctx context.Context, id string) (Trial, error) {
	if err := s.ensure(ctx); err != nil {
		return Trial{}, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+trialColumns+` FROM trials WHERE id=?`, id)
	if err != nil {
		return Trial{}, err
	}
	trials, err := scanTrials(rows)
	if err != nil {
		return Trial{}, err
	}
	if len(trials) == 0 {
		return Trial{}, ErrNotFound
	}
	return trials[0], nil
}

func (s *SQLStore) List(ctx context.Context, filter Filter) ([]Trial, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	where, args := []string{}, []any{}
	if filter.HostID != "" {
		where, args = append(where, "host_id=?"), append(args, filter.HostID)
	}
	if filter.Open {
		where = append(where, "state IN ('watching','undecided','revert_failed')")
	}
	if !filter.Since.IsZero() {
		where, args = append(where, "started_at>=?"), append(args, stamp(filter.Since))
	}
	query := `SELECT ` + trialColumns + ` FROM trials`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY started_at DESC"
	limit := filter.Limit
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	query += " LIMIT ?"
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return scanTrials(rows)
}

func scanTrials(rows *sql.Rows) ([]Trial, error) {
	defer rows.Close()
	out := []Trial{}
	for rows.Next() {
		var trial Trial
		var state, started, ends, baseline, spec, decided string
		if err := rows.Scan(&trial.ID, &trial.Kind, &trial.HostID, &trial.ClusterID, &trial.Object, &trial.ActorKind, &trial.ActorID, &started, &ends, &state, &trial.RestoreRef, &baseline, &trial.VerdictReason, &trial.ReasonEN, &trial.TaskID, &spec, &decided, &trial.DecidedBy, &trial.Label); err != nil {
			return nil, err
		}
		trial.State = State(state)
		trial.StartedAt, trial.EndsAt, trial.BaselineFrom = parseStamp(started), parseStamp(ends), parseStamp(baseline)
		if decided != "" {
			at := parseStamp(decided)
			trial.DecidedAt = &at
		}
		if spec != "" {
			if err := json.Unmarshal([]byte(spec), &trial.Spec); err != nil {
				return nil, errors.New("trial " + trial.ID + ": unreadable spec")
			}
		}
		out = append(out, trial)
	}
	return out, rows.Err()
}

// MemoryStore is for tests.
type MemoryStore struct {
	mu     sync.Mutex
	trials map[string]Trial
}

func (s *MemoryStore) Create(_ context.Context, trial Trial) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.trials == nil {
		s.trials = map[string]Trial{}
	}
	if _, ok := s.trials[trial.ID]; ok {
		return errors.New("duplicate trial id")
	}
	s.trials[trial.ID] = trial
	return nil
}

func (s *MemoryStore) Update(_ context.Context, trial Trial) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.trials[trial.ID]; !ok {
		return ErrNotFound
	}
	s.trials[trial.ID] = trial
	return nil
}

func (s *MemoryStore) Delete(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.trials, id)
	return nil
}

func (s *MemoryStore) Get(_ context.Context, id string) (Trial, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	trial, ok := s.trials[id]
	if !ok {
		return Trial{}, ErrNotFound
	}
	return trial, nil
}

func (s *MemoryStore) List(_ context.Context, filter Filter) ([]Trial, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Trial{}
	for _, trial := range s.trials {
		if filter.HostID != "" && trial.HostID != filter.HostID {
			continue
		}
		if filter.Open && !trial.State.Open() {
			continue
		}
		if !filter.Since.IsZero() && trial.StartedAt.Before(filter.Since) {
			continue
		}
		out = append(out, trial)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.After(out[j].StartedAt) })
	if filter.Limit > 0 && len(out) > filter.Limit {
		out = out[:filter.Limit]
	}
	return out, nil
}
