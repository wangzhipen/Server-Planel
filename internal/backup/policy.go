package backup

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

type Frequency string
type Storage string

const (
	Daily  Frequency = "daily"
	Weekly Frequency = "weekly"
	Local  Storage   = "local"
	OSS    Storage   = "oss"
)

var ErrPolicyInvalid = errors.New("backup policy is invalid")

type Policy struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Kind      Kind      `json:"kind"`
	Frequency Frequency `json:"frequency"`
	Retention int       `json:"retention"`
	Storage   Storage   `json:"storage"`
	Target    string    `json:"target,omitempty"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type PolicyStore struct {
	db    *sql.DB
	mu    sync.RWMutex
	items map[string]Policy
}

func NewPolicyStore(db *sql.DB) *PolicyStore {
	store := &PolicyStore{db: db, items: map[string]Policy{}}
	if db != nil {
		_, _ = db.ExecContext(context.Background(), `CREATE TABLE IF NOT EXISTS backup_policies (id TEXT PRIMARY KEY,name TEXT NOT NULL,kind TEXT NOT NULL,frequency TEXT NOT NULL,retention INTEGER NOT NULL,storage TEXT NOT NULL,target TEXT NOT NULL DEFAULT '',enabled INTEGER NOT NULL,created_at TEXT NOT NULL,updated_at TEXT NOT NULL)`)
	}
	return store
}

func (s *PolicyStore) Save(ctx context.Context, item Policy) (Policy, error) {
	if err := ValidatePolicy(item); err != nil {
		return Policy{}, err
	}
	if item.ID == "" {
		item.ID = uuid.NewString()
	}
	if item.CreatedAt.IsZero() {
		item.CreatedAt = time.Now().UTC()
	}
	item.UpdatedAt = time.Now().UTC()
	if s.db != nil {
		_, err := s.db.ExecContext(ctx, `INSERT INTO backup_policies(id,name,kind,frequency,retention,storage,target,enabled,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,kind=excluded.kind,frequency=excluded.frequency,retention=excluded.retention,storage=excluded.storage,target=excluded.target,enabled=excluded.enabled,updated_at=excluded.updated_at`, item.ID, item.Name, item.Kind, item.Frequency, item.Retention, item.Storage, item.Target, boolInt(item.Enabled), item.CreatedAt.Format(time.RFC3339Nano), item.UpdatedAt.Format(time.RFC3339Nano))
		return item, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[item.ID] = item
	return item, nil
}

func (s *PolicyStore) List(ctx context.Context) []Policy {
	if s == nil {
		return []Policy{}
	}
	if s.db != nil {
		rows, err := s.db.QueryContext(ctx, `SELECT id,name,kind,frequency,retention,storage,target,enabled,created_at,updated_at FROM backup_policies ORDER BY name,id`)
		if err != nil {
			return []Policy{}
		}
		defer rows.Close()
		items := []Policy{}
		for rows.Next() {
			var item Policy
			var enabled int
			var created, updated string
			if rows.Scan(&item.ID, &item.Name, &item.Kind, &item.Frequency, &item.Retention, &item.Storage, &item.Target, &enabled, &created, &updated) != nil {
				continue
			}
			item.Enabled = enabled != 0
			item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
			item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
			items = append(items, item)
		}
		return items
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	items := make([]Policy, 0, len(s.items))
	for _, item := range s.items {
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items
}

func (s *PolicyStore) Delete(ctx context.Context, id string) error {
	if s.db != nil {
		_, err := s.db.ExecContext(ctx, `DELETE FROM backup_policies WHERE id=?`, id)
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, id)
	return nil
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func ValidatePolicy(item Policy) error {
	item.Name = strings.TrimSpace(item.Name)
	item.Target = strings.TrimSpace(item.Target)
	if item.Name == "" || len(item.Name) > 128 || !validKind(item.Kind) || (item.Frequency != Daily && item.Frequency != Weekly) || (item.Storage != Local && item.Storage != OSS) || item.Retention < 1 || item.Retention > 365 || item.Storage == OSS && item.Target == "" {
		return ErrPolicyInvalid
	}
	return nil
}

func NewPolicy(name string, kind Kind, frequency Frequency, retention int, storage Storage, target string, now time.Time) (Policy, error) {
	item := Policy{ID: uuid.NewString(), Name: name, Kind: kind, Frequency: frequency, Retention: retention, Storage: storage, Target: target, Enabled: true, CreatedAt: now.UTC(), UpdatedAt: now.UTC()}
	if err := ValidatePolicy(item); err != nil {
		return Policy{}, err
	}
	return item, nil
}

func (p Policy) NextRun(now time.Time) time.Time {
	stamp := now.UTC().Truncate(24 * time.Hour)
	if p.Frequency == Weekly {
		return stamp.AddDate(0, 0, 7)
	}
	return stamp.Add(24 * time.Hour)
}
