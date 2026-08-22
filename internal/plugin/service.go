// Package plugin provides a deliberately small extension registry. Plugins
// describe UI/integration capabilities; they never receive shell or database
// execution privileges from the core panel.
package plugin

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalid   = errors.New("plugin metadata is invalid")
	ErrExists    = errors.New("plugin already registered")
	ErrMissing   = errors.New("plugin not found")
	ErrProtected = errors.New("built-in plugin cannot be disabled")
)

type Plugin struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Version     string    `json:"version"`
	Description string    `json:"description,omitempty"`
	Enabled     bool      `json:"enabled"`
	BuiltIn     bool      `json:"builtIn"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

type Service struct {
	db    *sql.DB
	mu    sync.RWMutex
	items map[string]Plugin
	now   func() time.Time
}

func NewService(db *sql.DB) *Service {
	s := &Service{db: db, items: make(map[string]Plugin), now: time.Now}
	if db != nil {
		_ = ensureSchema(context.Background(), db)
	}
	for _, item := range builtIns() {
		if err := s.Register(context.Background(), item); err != nil && !errors.Is(err, ErrExists) {
			continue
		}
	}
	return s
}

func builtIns() []Plugin {
	return []Plugin{
		{ID: "docker", Name: "Docker", Version: "v6", Description: "Docker 容器与 Compose 管理", Enabled: true, BuiltIn: true},
		{ID: "website", Name: "Website", Version: "v6", Description: "受控 Nginx 网站管理", Enabled: true, BuiltIn: true},
		{ID: "database", Name: "Database", Version: "v6", Description: "数据库状态与备份入口", Enabled: true, BuiltIn: true},
	}
}

func (s *Service) List(ctx context.Context) ([]Plugin, error) {
	if s == nil {
		return nil, ErrMissing
	}
	if s.db != nil {
		return listSQLite(ctx, s.db)
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	items := make([]Plugin, 0, len(s.items))
	for _, item := range s.items {
		items = append(items, item)
	}
	return items, nil
}

func (s *Service) Get(ctx context.Context, id string) (Plugin, error) {
	for _, item := range mustList(s.List(ctx)) {
		if item.ID == strings.ToLower(strings.TrimSpace(id)) {
			return item, nil
		}
	}
	return Plugin{}, ErrMissing
}

func mustList(items []Plugin, err error) []Plugin {
	if err != nil {
		return nil
	}
	return items
}

func (s *Service) Register(ctx context.Context, item Plugin) error {
	if s == nil || !valid(item) {
		return ErrInvalid
	}
	item.ID = strings.ToLower(strings.TrimSpace(item.ID))
	item.Name, item.Version, item.Description = strings.TrimSpace(item.Name), strings.TrimSpace(item.Version), strings.TrimSpace(item.Description)
	if item.UpdatedAt.IsZero() {
		item.UpdatedAt = s.now().UTC()
	}
	if s.db != nil {
		_, err := s.db.ExecContext(ctx, `INSERT INTO plugins (id,name,version,description,enabled,built_in,updated_at) VALUES (?,?,?,?,?,?,?)`, item.ID, item.Name, item.Version, item.Description, boolValue(item.Enabled), boolValue(item.BuiltIn), item.UpdatedAt.Format(time.RFC3339Nano))
		if err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "unique") {
				return ErrExists
			}
			return err
		}
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.items[item.ID]; exists {
		return ErrExists
	}
	s.items[item.ID] = item
	return nil
}

func (s *Service) SetEnabled(ctx context.Context, id string, enabled bool) (Plugin, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" {
		return Plugin{}, ErrInvalid
	}
	if s.db != nil {
		current, err := s.Get(ctx, id)
		if err != nil {
			return Plugin{}, err
		}
		if current.BuiltIn && !enabled {
			return Plugin{}, ErrProtected
		}
		result, err := s.db.ExecContext(ctx, `UPDATE plugins SET enabled=?,updated_at=? WHERE id=?`, boolValue(enabled), s.now().UTC().Format(time.RFC3339Nano), id)
		if err != nil {
			return Plugin{}, err
		}
		if count, _ := result.RowsAffected(); count != 1 {
			return Plugin{}, ErrMissing
		}
		return s.Get(ctx, id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.items[id]
	if !ok {
		return Plugin{}, ErrMissing
	}
	if item.BuiltIn && !enabled {
		return Plugin{}, ErrProtected
	}
	item.Enabled, item.UpdatedAt = enabled, s.now().UTC()
	s.items[id] = item
	return item, nil
}

func valid(item Plugin) bool {
	if strings.TrimSpace(item.ID) == "" || len(item.ID) > 64 || strings.TrimSpace(item.Name) == "" || len(item.Name) > 128 || strings.TrimSpace(item.Version) == "" || len(item.Version) > 64 {
		return false
	}
	for _, r := range strings.ToLower(strings.TrimSpace(item.ID)) {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return len(item.Description) <= 512
}

func ensureSchema(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS plugins (id TEXT PRIMARY KEY,name TEXT NOT NULL,version TEXT NOT NULL,description TEXT NOT NULL DEFAULT '',enabled INTEGER NOT NULL,built_in INTEGER NOT NULL,updated_at TEXT NOT NULL);`)
	return err
}

func listSQLite(ctx context.Context, db *sql.DB) ([]Plugin, error) {
	rows, err := db.QueryContext(ctx, `SELECT id,name,version,description,enabled,built_in,updated_at FROM plugins ORDER BY name COLLATE NOCASE,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Plugin{}
	for rows.Next() {
		var item Plugin
		var enabled, builtIn int
		var stamp string
		if err := rows.Scan(&item.ID, &item.Name, &item.Version, &item.Description, &enabled, &builtIn, &stamp); err != nil {
			return nil, err
		}
		item.Enabled, item.BuiltIn = enabled != 0, builtIn != 0
		item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, stamp)
		items = append(items, item)
	}
	return items, rows.Err()
}

func boolValue(value bool) int {
	if value {
		return 1
	}
	return 0
}
