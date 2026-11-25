package backupcenter

import (
	"context"
	"database/sql"
	"encoding/json"
	"sort"
	"sync"
	"time"
)

// PanelDrillStore keeps the off-site panel restore drills and the claims that
// keep two panel processes from drilling the same target at once.
type PanelDrillStore interface {
	SavePanelDrill(ctx context.Context, drill PanelDrill) error
	// ListPanelDrills is newest first; an empty target lists every target.
	ListPanelDrills(ctx context.Context, targetID string, limit int) ([]PanelDrill, error)
	PrunePanelDrills(ctx context.Context, before time.Time) error
	// ClaimPanelDrill takes the target's drill claim until the given time
	// unless another owner holds an unexpired one.
	ClaimPanelDrill(ctx context.Context, targetID, owner string, now, until time.Time) (bool, error)
	ReleasePanelDrill(ctx context.Context, targetID, owner string) error
}

// ---- memory (tests, and a panel without a database) ----

type memoryPanelDrillStore struct {
	mu     sync.Mutex
	drills map[string]PanelDrill
	claims map[string]panelDrillClaim
}

type panelDrillClaim struct {
	owner string
	until time.Time
}

func NewMemoryPanelDrillStore() PanelDrillStore {
	return &memoryPanelDrillStore{drills: map[string]PanelDrill{}, claims: map[string]panelDrillClaim{}}
}

func (m *memoryPanelDrillStore) SavePanelDrill(_ context.Context, drill PanelDrill) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.drills[drill.ID] = drill
	return nil
}

func (m *memoryPanelDrillStore) ListPanelDrills(_ context.Context, targetID string, limit int) ([]PanelDrill, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	items := []PanelDrill{}
	for _, drill := range m.drills {
		if targetID == "" || drill.TargetID == targetID {
			items = append(items, drill)
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].StartedAt.After(items[j].StartedAt) })
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	return items, nil
}

func (m *memoryPanelDrillStore) PrunePanelDrills(_ context.Context, before time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, drill := range m.drills {
		if drill.StartedAt.Before(before) {
			delete(m.drills, id)
		}
	}
	return nil
}

func (m *memoryPanelDrillStore) ClaimPanelDrill(_ context.Context, targetID, owner string, now, until time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if current, ok := m.claims[targetID]; ok && current.owner != owner && current.until.After(now) {
		return false, nil
	}
	m.claims[targetID] = panelDrillClaim{owner: owner, until: until}
	return true, nil
}

func (m *memoryPanelDrillStore) ReleasePanelDrill(_ context.Context, targetID, owner string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if current, ok := m.claims[targetID]; ok && current.owner == owner {
		delete(m.claims, targetID)
	}
	return nil
}

// ---- SQL: SQLite in tests, PostgreSQL in production (postgres_schema.sql) ----

// SQLPanelDrillStore keeps one row per drill, the report as JSON, and one
// claim row per target. Times are fixed-width UTC text, as in backup_drills,
// so both databases compare them the same way.
type SQLPanelDrillStore struct {
	db    *sql.DB
	mu    sync.Mutex
	ready bool
}

func NewSQLPanelDrillStore(db *sql.DB) *SQLPanelDrillStore { return &SQLPanelDrillStore{db: db} }

func (s *SQLPanelDrillStore) ensure(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ready {
		return nil
	}
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS panel_offsite_drills (id TEXT PRIMARY KEY, target_id TEXT NOT NULL, status TEXT NOT NULL, at TEXT NOT NULL, data TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS panel_offsite_drills_target ON panel_offsite_drills(target_id, at)`,
		`CREATE TABLE IF NOT EXISTS panel_offsite_drill_claims (target_id TEXT PRIMARY KEY, owner TEXT NOT NULL, expires_at TEXT NOT NULL)`,
	} {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	s.ready = true
	return nil
}

func (s *SQLPanelDrillStore) SavePanelDrill(ctx context.Context, drill PanelDrill) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	raw, err := json.Marshal(drill)
	if err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, `UPDATE panel_offsite_drills SET status=?, data=? WHERE id=?`, drill.Status, string(raw), drill.ID)
	if err != nil {
		return err
	}
	if count, _ := result.RowsAffected(); count > 0 {
		return nil
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO panel_offsite_drills (id, target_id, status, at, data) VALUES (?,?,?,?,?)`, drill.ID, drill.TargetID, drill.Status, drillStamp(drill.StartedAt), string(raw))
	return err
}

func (s *SQLPanelDrillStore) ListPanelDrills(ctx context.Context, targetID string, limit int) ([]PanelDrill, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 1000 {
		limit = 1000
	}
	query, args := `SELECT data FROM panel_offsite_drills`, []any{}
	if targetID != "" {
		query, args = query+` WHERE target_id=?`, append(args, targetID)
	}
	query += ` ORDER BY at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []PanelDrill{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var drill PanelDrill
		if json.Unmarshal([]byte(raw), &drill) == nil {
			items = append(items, drill)
		}
	}
	return items, rows.Err()
}

func (s *SQLPanelDrillStore) PrunePanelDrills(ctx context.Context, before time.Time) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM panel_offsite_drills WHERE at < ?`, drillStamp(before))
	return err
}

func (s *SQLPanelDrillStore) ClaimPanelDrill(ctx context.Context, targetID, owner string, now, until time.Time) (bool, error) {
	if err := s.ensure(ctx); err != nil {
		return false, err
	}
	// One statement, so two processes cannot both see the claim free.
	result, err := s.db.ExecContext(ctx, `INSERT INTO panel_offsite_drill_claims (target_id, owner, expires_at) VALUES (?,?,?)
ON CONFLICT (target_id) DO UPDATE SET owner=excluded.owner, expires_at=excluded.expires_at
WHERE panel_offsite_drill_claims.owner=excluded.owner OR panel_offsite_drill_claims.expires_at<=?`, targetID, owner, drillStamp(until), drillStamp(now))
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}

func (s *SQLPanelDrillStore) ReleasePanelDrill(ctx context.Context, targetID, owner string) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM panel_offsite_drill_claims WHERE target_id=? AND owner=?`, targetID, owner)
	return err
}
