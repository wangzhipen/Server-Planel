package backupcenter

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Drill reports live in the backup_drills table (design V): one row per
// drill, the archive check and the restore-to-VM check alike, kept for a
// year. Reports written before the table existed are moved over once from
// the settings key they used to live in.

const (
	DrillModeArchive = "archive"
	DrillModeVM      = "vm"

	DrillRunning   = "running"
	DrillPassed    = "passed"
	DrillFailed    = "failed"
	DrillCancelled = "cancelled"
	DrillSkipped   = "skipped"

	drillsRetention = 365 * 24 * time.Hour
)

// ErrDrillNotFound is an unknown drill report.
var ErrDrillNotFound = errors.New("no such drill")

// DrillStore keeps drill reports.
type DrillStore interface {
	SaveDrill(ctx context.Context, drill Drill) error
	GetDrill(ctx context.Context, id string) (Drill, error)
	// ListDrills is newest first; an empty policy lists every policy.
	ListDrills(ctx context.Context, policyID string, limit int) ([]Drill, error)
	PruneDrills(ctx context.Context, before time.Time) error
}

// Finished reports whether a drill has stopped running.
func (d Drill) Finished() bool { return d.Status != DrillRunning }

// normalizeDrill fills what reports from before the table lacked.
func normalizeDrill(drill Drill) Drill {
	if drill.ID == "" {
		drill.ID = "drill-" + uuid.NewString()
	}
	if drill.Mode == "" {
		drill.Mode = DrillModeArchive
	}
	if drill.Status == "" {
		drill.Status = DrillFailed
		if drill.OK {
			drill.Status = DrillPassed
		}
	}
	if drill.Steps == nil {
		drill.Steps = []DrillStep{}
	}
	return drill
}

// SQLDrillStore keeps drills in SQLite (tests) or PostgreSQL. Times are
// TEXT stamps so both read them the same way.
type SQLDrillStore struct {
	db    *sql.DB
	mu    sync.Mutex
	ready bool
}

func NewSQLDrillStore(db *sql.DB) *SQLDrillStore { return &SQLDrillStore{db: db} }

func drillStamp(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05.000000000Z") }

func (s *SQLDrillStore) ensure(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ready {
		return nil
	}
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS backup_drills (id TEXT PRIMARY KEY, policy_id TEXT NOT NULL, mode TEXT NOT NULL, status TEXT NOT NULL, at TEXT NOT NULL, data TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS backup_drills_policy ON backup_drills(policy_id, at)`,
		`CREATE INDEX IF NOT EXISTS backup_drills_status ON backup_drills(status)`,
	} {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	s.ready = true
	return nil
}

func (s *SQLDrillStore) SaveDrill(ctx context.Context, drill Drill) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	drill = normalizeDrill(drill)
	raw, err := json.Marshal(drill)
	if err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, `UPDATE backup_drills SET status=?, data=? WHERE id=?`, drill.Status, string(raw), drill.ID)
	if err != nil {
		return err
	}
	if count, _ := result.RowsAffected(); count > 0 {
		return nil
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO backup_drills (id, policy_id, mode, status, at, data) VALUES (?,?,?,?,?,?)`, drill.ID, drill.PolicyID, drill.Mode, drill.Status, drillStamp(drill.At), string(raw))
	return err
}

func (s *SQLDrillStore) GetDrill(ctx context.Context, id string) (Drill, error) {
	if err := s.ensure(ctx); err != nil {
		return Drill{}, err
	}
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT data FROM backup_drills WHERE id=?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return Drill{}, ErrDrillNotFound
	}
	if err != nil {
		return Drill{}, err
	}
	var drill Drill
	if err := json.Unmarshal([]byte(raw), &drill); err != nil {
		return Drill{}, err
	}
	return normalizeDrill(drill), nil
}

func (s *SQLDrillStore) ListDrills(ctx context.Context, policyID string, limit int) ([]Drill, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 5000 {
		limit = 5000
	}
	query, args := `SELECT data FROM backup_drills`, []any{}
	if policyID != "" {
		query, args = query+` WHERE policy_id=?`, append(args, policyID)
	}
	query += ` ORDER BY at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Drill{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var drill Drill
		if json.Unmarshal([]byte(raw), &drill) == nil {
			out = append(out, normalizeDrill(drill))
		}
	}
	return out, rows.Err()
}

func (s *SQLDrillStore) PruneDrills(ctx context.Context, before time.Time) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM backup_drills WHERE at < ? AND status <> ?`, drillStamp(before), DrillRunning)
	return err
}

// MemoryDrillStore is for tests and panels without a database.
type MemoryDrillStore struct {
	mu     sync.Mutex
	drills map[string]Drill
}

func NewMemoryDrillStore() *MemoryDrillStore { return &MemoryDrillStore{drills: map[string]Drill{}} }

func (s *MemoryDrillStore) SaveDrill(_ context.Context, drill Drill) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	drill = normalizeDrill(drill)
	s.drills[drill.ID] = drill
	return nil
}

func (s *MemoryDrillStore) GetDrill(_ context.Context, id string) (Drill, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	drill, ok := s.drills[id]
	if !ok {
		return Drill{}, ErrDrillNotFound
	}
	return drill, nil
}

func (s *MemoryDrillStore) ListDrills(_ context.Context, policyID string, limit int) ([]Drill, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Drill{}
	for _, drill := range s.drills {
		if policyID == "" || drill.PolicyID == policyID {
			out = append(out, drill)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *MemoryDrillStore) PruneDrills(_ context.Context, before time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, drill := range s.drills {
		if drill.At.Before(before) && drill.Status != DrillRunning {
			delete(s.drills, id)
		}
	}
	return nil
}

// MoveDrillsToStore copies the reports kept in the settings key into the
// drill table once, then empties the key. It is safe to run on every start.
func (s *Service) MoveDrillsToStore(ctx context.Context) (int, error) {
	if s == nil || s.DrillStore == nil || s.Settings == nil {
		return 0, nil
	}
	raw, ok, err := s.Settings.Get(ctx, drillsKey)
	if err != nil || !ok || raw == "" || raw == "{}" {
		return 0, err
	}
	old := map[string][]Drill{}
	if err := json.Unmarshal([]byte(raw), &old); err != nil {
		return 0, err
	}
	moved := 0
	for policyID, list := range old {
		for _, drill := range list {
			drill.PolicyID = policyID
			if err := s.DrillStore.SaveDrill(ctx, normalizeDrill(drill)); err != nil {
				return moved, err
			}
			moved++
		}
	}
	return moved, s.Settings.SetMany(ctx, map[string]string{drillsKey: "{}"})
}

// SaveDrillReport records a drill (any mode) and drops reports older than a
// year.
func (s *Service) SaveDrillReport(ctx context.Context, drill Drill) error {
	return s.saveDrill(ctx, drill)
}

// DrillReport is one drill report, for an administrator or the policy's
// readers.
func (s *Service) DrillReport(ctx context.Context, id string) (Drill, error) {
	if s.DrillStore == nil {
		return Drill{}, ErrDrillNotFound
	}
	return s.DrillStore.GetDrill(ctx, id)
}

// RecentDrills lists drills of every mode, newest first.
func (s *Service) RecentDrills(ctx context.Context, policyID string, limit int) ([]Drill, error) {
	if s.DrillStore == nil {
		drills, err := s.loadDrills(ctx)
		out := []Drill{}
		for id, list := range drills {
			if policyID != "" && id != policyID {
				continue
			}
			out = append(out, list...)
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
		if limit > 0 && len(out) > limit {
			out = out[:limit]
		}
		return out, err
	}
	return s.DrillStore.ListDrills(ctx, policyID, limit)
}
