package plugin

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/mcp"
	"time"
)

var ErrLifecyclePending = errors.New("plugin lifecycle reconciliation pending")

type LifecycleJournal struct {
	MCPBefore  *mcp.ConnectorView
	Snapshot   bool
	UserID     string
	MCPExisted bool
	Owner      string
	PluginID   string
	Previous   *Plugin
	Expires    time.Time
}

func (s *Service) journalSchema(ctx context.Context) error {
	if s.db == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.journalReady {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS plugin_lifecycle_journal (id TEXT PRIMARY KEY,owner TEXT NOT NULL,payload TEXT NOT NULL)`)
	if err == nil {
		s.journalReady = true
	}
	return err
}
func (s *Service) Lifecycle(ctx context.Context) (*LifecycleJournal, error) {
	if s.db == nil {
		s.mu.RLock()
		defer s.mu.RUnlock()
		if s.journal == nil {
			return nil, nil
		}
		copy := *s.journal
		return &copy, nil
	}
	if err := s.journalSchema(ctx); err != nil {
		return nil, err
	}
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT payload FROM plugin_lifecycle_journal WHERE id='registry'`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var j LifecycleJournal
	err = json.Unmarshal([]byte(raw), &j)
	return &j, err
}
func (s *Service) BeginLifecycle(ctx context.Context, j LifecycleJournal) error {
	if s.db == nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.journal != nil {
			return ErrLifecyclePending
		}
		s.journal = &j
		return nil
	}
	if err := s.journalSchema(ctx); err != nil {
		return err
	}
	raw, err := json.Marshal(j)
	if err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, `INSERT INTO plugin_lifecycle_journal(id,owner,payload) VALUES('registry',?,?)`, j.Owner, string(raw))
	_ = result
	return err
}
func (s *Service) ClaimLifecycle(ctx context.Context, oldOwner string, j LifecycleJournal) (bool, error) {
	if s.db == nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.journal == nil || s.journal.Owner != oldOwner {
			return false, nil
		}
		s.journal = &j
		return true, nil
	}
	raw, err := json.Marshal(j)
	if err != nil {
		return false, err
	}
	r, err := s.db.ExecContext(ctx, `UPDATE plugin_lifecycle_journal SET owner=?,payload=? WHERE id='registry' AND owner=?`, j.Owner, string(raw), oldOwner)
	if err != nil {
		return false, err
	}
	n, err := r.RowsAffected()
	return n == 1, err
}
func (s *Service) ClearLifecycle(ctx context.Context, owner string) error {
	if s.db == nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.journal != nil && s.journal.Owner == owner {
			s.journal = nil
		}
		return nil
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM plugin_lifecycle_journal WHERE id='registry' AND owner=?`, owner)
	return err
}
func (s *Service) CanUninstall(ctx context.Context, id string) error {
	item, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if item.BuiltIn {
		return ErrProtected
	}
	items, err := s.List(ctx)
	if err != nil {
		return err
	}
	for _, other := range items {
		for _, dependency := range other.Dependencies {
			if dependency == id {
				return ErrRequired
			}
		}
	}
	return nil
}

func (s *Service) RestoreLifecyclePlugin(ctx context.Context, item Plugin) error {
	if _, err := s.Get(ctx, item.ID); errors.Is(err, ErrMissing) {
		return s.Register(ctx, item)
	} else if err != nil {
		return err
	}
	if s.db != nil {
		_, err := s.db.ExecContext(ctx, `UPDATE plugins SET enabled=?,status=?,updated_at=? WHERE id=?`, boolValue(item.Enabled), item.Status, item.UpdatedAt.UTC().Format(time.RFC3339Nano), item.ID)
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[item.ID] = item
	return nil
}

// StableReader keeps deployment admission closed only for the plugin whose
// persisted lifecycle is incomplete; other plugins continue to operate.
type StableReader struct{ Registry *Service }

func (s StableReader) Get(ctx context.Context, id string) (Plugin, error) {
	j, err := s.Registry.Lifecycle(ctx)
	if err != nil {
		return Plugin{}, err
	}
	if j != nil && j.PluginID == id {
		return Plugin{}, ErrLifecyclePending
	}
	return s.Registry.Get(ctx, id)
}
