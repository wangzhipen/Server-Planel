package remedy

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/dbtime"
	"github.com/google/uuid"
)

// The track record of the panel's fixes (trust ladder, design T): one row
// per fix that ended (dry runs and skipped automatic fixes included), and
// one row per change of a category's mode. The cooldowns and the hourly
// limit are read from the runs, so a restart does not reset them.

// Run modes.
const (
	RunManual = "manual"
	RunAuto   = "auto"
	RunDryRun = "dryrun"
)

// Run outcomes; "running" is a fix that has not ended yet.
const (
	OutcomeRunning    = "running"
	OutcomeVerified   = "verified"
	OutcomeUnresolved = "unresolved"
	OutcomeFailed     = "failed"
	OutcomeCancelled  = "cancelled"
	OutcomeSkipped    = "skipped"
	OutcomeDryRun     = "dryrun"
	OutcomeUndone     = "undone"
)

// Run is one fix of an alert.
type Run struct {
	ID         string     `json:"id"`
	EventID    string     `json:"eventId"`
	RunbookID  string     `json:"runbookId"`
	Category   string     `json:"category"`
	HostID     string     `json:"hostId"`
	Mode       string     `json:"mode"`
	Outcome    string     `json:"outcome"`
	By         string     `json:"by"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	Note       string     `json:"note,omitempty"`
	// FollowedBy (dry runs only) is the outcome of the manual run of the
	// same runbook on the same host within a day after it, if there was one.
	FollowedBy string `json:"followedBy,omitempty"`
}

// LadderEntry is one change of a category's mode.
type LadderEntry struct {
	ID       string    `json:"id"`
	Category string    `json:"category"`
	From     string    `json:"from"`
	To       string    `json:"to"`
	Reason   string    `json:"reason"`
	By       string    `json:"by"`
	Hosts    []string  `json:"hosts"`
	At       time.Time `json:"at"`
}

// TrackStore keeps runs and ladder changes.
type TrackStore interface {
	SaveRun(ctx context.Context, run Run) error
	Runs(ctx context.Context, since time.Time, category, hostID string) ([]Run, error)
	AddLadder(ctx context.Context, entry LadderEntry) error
	Ladder(ctx context.Context, category string, limit int) ([]LadderEntry, error)
}

// RunID is a run's stable id: the alert and when the fix started, so the
// backfill from the alerts and the live record agree.
func RunID(eventID string, startedAt time.Time) string {
	return eventID + "@" + stamp(startedAt)
}

// stamp is a fixed-width UTC time, so text columns sort by time.
func stamp(at time.Time) string {
	return at.UTC().Format("2006-01-02T15:04:05.000000000Z")
}

// SQLTrackStore keeps the track record in the panel database (SQLite, or
// PostgreSQL through the compatibility layer; the tables are also in
// internal/migration/postgres_schema.sql).
type SQLTrackStore struct {
	db    *sql.DB
	mu    sync.Mutex
	ready bool
}

func NewSQLTrackStore(db *sql.DB) *SQLTrackStore { return &SQLTrackStore{db: db} }

func (s *SQLTrackStore) ensure(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ready {
		return nil
	}
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS remedy_runs (id TEXT PRIMARY KEY, event_id TEXT NOT NULL, runbook_id TEXT NOT NULL, category TEXT NOT NULL DEFAULT '', host_id TEXT NOT NULL DEFAULT '', mode TEXT NOT NULL, outcome TEXT NOT NULL, run_by TEXT NOT NULL DEFAULT '', started_at TEXT NOT NULL, finished_at TEXT NOT NULL DEFAULT '', note TEXT NOT NULL DEFAULT '', followed_by TEXT NOT NULL DEFAULT '')`,
		`CREATE INDEX IF NOT EXISTS remedy_runs_started ON remedy_runs(started_at)`,
		`CREATE INDEX IF NOT EXISTS remedy_runs_host ON remedy_runs(host_id, runbook_id, started_at)`,
		`CREATE TABLE IF NOT EXISTS remedy_ladder_log (id TEXT PRIMARY KEY, category TEXT NOT NULL, from_mode TEXT NOT NULL, to_mode TEXT NOT NULL, reason TEXT NOT NULL DEFAULT '', changed_by TEXT NOT NULL DEFAULT '', hosts TEXT NOT NULL DEFAULT '[]', changed_at TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS remedy_ladder_log_category ON remedy_ladder_log(category, changed_at)`,
	} {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	s.ready = true
	return nil
}

func (s *SQLTrackStore) SaveRun(ctx context.Context, run Run) error {
	if s == nil || s.db == nil {
		return nil
	}
	if err := s.ensure(ctx); err != nil {
		return err
	}
	if run.ID == "" {
		run.ID = RunID(run.EventID, run.StartedAt)
	}
	finished := ""
	if run.FinishedAt != nil {
		finished = stamp(*run.FinishedAt)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO remedy_runs (id,event_id,runbook_id,category,host_id,mode,outcome,run_by,started_at,finished_at,note,followed_by) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET outcome=excluded.outcome, finished_at=excluded.finished_at, note=excluded.note`,
		run.ID, run.EventID, run.RunbookID, run.Category, run.HostID, run.Mode, run.Outcome, run.By, stamp(run.StartedAt), finished, clip(run.Note, 1000), run.FollowedBy)
	if err != nil {
		return err
	}
	// A manual run of a runbook that was dry-run on the host within a day
	// says whether the dry run was right.
	if run.Mode == RunManual && run.FinishedAt != nil && run.Outcome != OutcomeRunning {
		_, err = s.db.ExecContext(ctx, `UPDATE remedy_runs SET followed_by=? WHERE mode=? AND followed_by='' AND host_id=? AND runbook_id=? AND started_at<=? AND started_at>=?`,
			run.Outcome, RunDryRun, run.HostID, run.RunbookID, stamp(run.StartedAt), stamp(run.StartedAt.Add(-24*time.Hour)))
	}
	return err
}

func (s *SQLTrackStore) Runs(ctx context.Context, since time.Time, category, hostID string) ([]Run, error) {
	if s == nil || s.db == nil {
		return []Run{}, nil
	}
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	query := `SELECT id,event_id,runbook_id,category,host_id,mode,outcome,run_by,started_at,finished_at,note,followed_by FROM remedy_runs WHERE started_at>=?`
	args := []any{stamp(since)}
	if category != "" {
		query += ` AND category=?`
		args = append(args, category)
	}
	if hostID != "" {
		query += ` AND host_id=?`
		args = append(args, hostID)
	}
	rows, err := s.db.QueryContext(ctx, query+` ORDER BY started_at DESC LIMIT 5000`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		var run Run
		var finished dbtime.Time
		if err := rows.Scan(&run.ID, &run.EventID, &run.RunbookID, &run.Category, &run.HostID, &run.Mode, &run.Outcome, &run.By, dbtime.Into{Target: &run.StartedAt}, &finished, &run.Note, &run.FollowedBy); err != nil {
			return nil, err
		}
		run.FinishedAt = finished.Ptr()
		out = append(out, run)
	}
	return out, rows.Err()
}

func (s *SQLTrackStore) AddLadder(ctx context.Context, entry LadderEntry) error {
	if s == nil || s.db == nil {
		return nil
	}
	if err := s.ensure(ctx); err != nil {
		return err
	}
	if entry.ID == "" {
		entry.ID = uuid.NewString()
	}
	if entry.Hosts == nil {
		entry.Hosts = []string{}
	}
	hosts, _ := json.Marshal(entry.Hosts)
	_, err := s.db.ExecContext(ctx, `INSERT INTO remedy_ladder_log (id,category,from_mode,to_mode,reason,changed_by,hosts,changed_at) VALUES (?,?,?,?,?,?,?,?)`,
		entry.ID, entry.Category, entry.From, entry.To, clip(entry.Reason, 1000), entry.By, string(hosts), stamp(entry.At))
	return err
}

func (s *SQLTrackStore) Ladder(ctx context.Context, category string, limit int) ([]LadderEntry, error) {
	if s == nil || s.db == nil {
		return []LadderEntry{}, nil
	}
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	query := `SELECT id,category,from_mode,to_mode,reason,changed_by,hosts,changed_at FROM remedy_ladder_log`
	args := []any{}
	if category != "" {
		query += ` WHERE category=?`
		args = append(args, category)
	}
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query+` ORDER BY changed_at DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LadderEntry{}
	for rows.Next() {
		var entry LadderEntry
		var hosts string
		if err := rows.Scan(&entry.ID, &entry.Category, &entry.From, &entry.To, &entry.Reason, &entry.By, &hosts, dbtime.Into{Target: &entry.At}); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(hosts), &entry.Hosts)
		if entry.Hosts == nil {
			entry.Hosts = []string{}
		}
		out = append(out, entry)
	}
	return out, rows.Err()
}

// MemoryTrackStore is for tests.
type MemoryTrackStore struct {
	mu     sync.Mutex
	runs   map[string]Run
	ladder []LadderEntry
}

func NewMemoryTrackStore() *MemoryTrackStore { return &MemoryTrackStore{runs: map[string]Run{}} }

func (m *MemoryTrackStore) SaveRun(_ context.Context, run Run) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if run.ID == "" {
		run.ID = RunID(run.EventID, run.StartedAt)
	}
	if old, ok := m.runs[run.ID]; ok {
		old.Outcome, old.FinishedAt, old.Note = run.Outcome, run.FinishedAt, run.Note
		run = old
	}
	m.runs[run.ID] = run
	if run.Mode == RunManual && run.FinishedAt != nil && run.Outcome != OutcomeRunning {
		for id, other := range m.runs {
			if other.Mode == RunDryRun && other.FollowedBy == "" && other.HostID == run.HostID && other.RunbookID == run.RunbookID && !other.StartedAt.After(run.StartedAt) && !other.StartedAt.Before(run.StartedAt.Add(-24*time.Hour)) {
				other.FollowedBy = run.Outcome
				m.runs[id] = other
			}
		}
	}
	return nil
}

func (m *MemoryTrackStore) Runs(_ context.Context, since time.Time, category, hostID string) ([]Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Run{}
	for _, run := range m.runs {
		if run.StartedAt.Before(since) || category != "" && run.Category != category || hostID != "" && run.HostID != hostID {
			continue
		}
		out = append(out, run)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.After(out[j].StartedAt) })
	return out, nil
}

func (m *MemoryTrackStore) AddLadder(_ context.Context, entry LadderEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if entry.ID == "" {
		entry.ID = uuid.NewString()
	}
	if entry.Hosts == nil {
		entry.Hosts = []string{}
	}
	m.ladder = append([]LadderEntry{entry}, m.ladder...)
	return nil
}

func (m *MemoryTrackStore) Ladder(_ context.Context, category string, limit int) ([]LadderEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []LadderEntry{}
	for _, entry := range m.ladder {
		if category == "" || entry.Category == category {
			out = append(out, entry)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func clip(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	cut := limit
	for cut > 0 && (value[cut]&0xC0) == 0x80 {
		cut--
	}
	return value[:cut]
}

// ErrNoTrack is returned when the track record is asked for but not kept.
var ErrNoTrack = errors.New("the fix track record is not available")

// categoryOf is the autonomy category of a runbook ("" for the
// administrator's own runbooks).
func categoryOf(runbookID string) string {
	if item, ok := template(runbookID); ok {
		return item.Category
	}
	return ""
}

// riskOf is a category's level: the level of its built-in runbooks (the
// highest when there are several); "" for an unknown category.
func riskOf(category string) string {
	risk := ""
	for _, item := range templates {
		if item.Category != category {
			continue
		}
		if risk == "" || strings.Compare(item.Risk, risk) > 0 {
			risk = item.Risk
		}
	}
	return risk
}
