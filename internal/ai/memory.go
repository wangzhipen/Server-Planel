package ai

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

// MemoryScope is intentionally closed. Memory is an operational aid, never a
// general purpose secret store.
type MemoryScope string

const (
	MemoryConversation MemoryScope = "conversation"
	MemoryUser         MemoryScope = "user"
	MemoryHost         MemoryScope = "host"
	MemoryProject      MemoryScope = "project"
	MemoryTask         MemoryScope = "task"
	MemoryDecision     MemoryScope = "decision"
)

var (
	ErrMemoryInvalid   = errors.New("AI memory entry is invalid")
	ErrMemorySensitive = errors.New("AI memory entry contains sensitive data")
)

type MemoryEntry struct {
	ID         string
	UserID     string
	Scope      MemoryScope
	HostID     string
	ProjectID  string
	TaskID     string
	Key        string
	Value      string
	Confidence float64
	ExpiresAt  *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

type MemoryStore struct {
	DB  *sql.DB
	Now func() time.Time
}

func NewMemoryStore(db *sql.DB) *MemoryStore {
	store := &MemoryStore{DB: db, Now: time.Now}
	if db != nil {
		_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS ai_memory_entries (
 id TEXT PRIMARY KEY, user_id TEXT NOT NULL, scope TEXT NOT NULL, host_id TEXT NOT NULL DEFAULT '', project_id TEXT NOT NULL DEFAULT '', task_id TEXT NOT NULL DEFAULT '', memory_key TEXT NOT NULL, value TEXT NOT NULL, confidence REAL NOT NULL DEFAULT 1, expires_at TEXT, created_at TEXT NOT NULL, updated_at TEXT NOT NULL
); CREATE INDEX IF NOT EXISTS ai_memory_user_scope_updated ON ai_memory_entries(user_id, scope, updated_at DESC); CREATE UNIQUE INDEX IF NOT EXISTS ai_memory_scope_key ON ai_memory_entries(user_id, scope, host_id, project_id, task_id, memory_key);`)
	}
	return store
}

func NewPostgresMemoryStore(db *sql.DB) *MemoryStore {
	return &MemoryStore{DB: db, Now: time.Now}
}

func (s *MemoryStore) Put(ctx context.Context, entry MemoryEntry) (MemoryEntry, error) {
	if s == nil || s.DB == nil || strings.TrimSpace(entry.UserID) == "" || !validMemoryScope(entry.Scope) || strings.TrimSpace(entry.Key) == "" || strings.TrimSpace(entry.Value) == "" || len(entry.Key) > 160 || len(entry.Value) > 4000 {
		return MemoryEntry{}, ErrMemoryInvalid
	}
	if containsSensitiveMemory(entry.Key) || containsSensitiveMemory(entry.Value) {
		return MemoryEntry{}, ErrMemorySensitive
	}
	if entry.Scope == MemoryHost && strings.TrimSpace(entry.HostID) == "" {
		return MemoryEntry{}, ErrMemoryInvalid
	}
	if entry.Confidence <= 0 {
		entry.Confidence = 1
	}
	if entry.Confidence > 1 {
		return MemoryEntry{}, ErrMemoryInvalid
	}
	now := time.Now().UTC()
	if s.Now != nil {
		now = s.Now().UTC()
	}
	entry.UserID, entry.Key, entry.Value = strings.TrimSpace(entry.UserID), strings.TrimSpace(entry.Key), strings.TrimSpace(entry.Value)
	entry.UpdatedAt = now
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = now
	}
	if entry.ID == "" {
		entry.ID = uuid.NewString()
	}
	// Update first and insert only when no row matched. This avoids SQLite's
	// INSERT OR REPLACE delete/insert side effect and maps cleanly to PostgreSQL.
	result, err := s.DB.ExecContext(ctx, `UPDATE ai_memory_entries SET value=?, confidence=?, expires_at=?, updated_at=? WHERE user_id=? AND scope=? AND host_id=? AND project_id=? AND task_id=? AND memory_key=?`, entry.Value, entry.Confidence, nullableTime(entry.ExpiresAt), entry.UpdatedAt.Format(time.RFC3339Nano), entry.UserID, entry.Scope, entry.HostID, entry.ProjectID, entry.TaskID, entry.Key)
	if err != nil {
		return MemoryEntry{}, err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		if _, err = s.DB.ExecContext(ctx, `INSERT INTO ai_memory_entries (id,user_id,scope,host_id,project_id,task_id,memory_key,value,confidence,expires_at,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`, entry.ID, entry.UserID, entry.Scope, entry.HostID, entry.ProjectID, entry.TaskID, entry.Key, entry.Value, entry.Confidence, nullableTime(entry.ExpiresAt), entry.CreatedAt.Format(time.RFC3339Nano), entry.UpdatedAt.Format(time.RFC3339Nano)); err != nil {
			// Another writer may have inserted the same scoped key between the
			// update and insert. The unique index makes that race safe; converge
			// on the existing row instead of surfacing a spurious failure.
			if !strings.Contains(strings.ToLower(err.Error()), "unique") {
				return MemoryEntry{}, err
			}
			if _, updateErr := s.DB.ExecContext(ctx, `UPDATE ai_memory_entries SET value=?, confidence=?, expires_at=?, updated_at=? WHERE user_id=? AND scope=? AND host_id=? AND project_id=? AND task_id=? AND memory_key=?`, entry.Value, entry.Confidence, nullableTime(entry.ExpiresAt), entry.UpdatedAt.Format(time.RFC3339Nano), entry.UserID, entry.Scope, entry.HostID, entry.ProjectID, entry.TaskID, entry.Key); updateErr != nil {
				return MemoryEntry{}, updateErr
			}
		}
	}
	return entry, nil
}

func (s *MemoryStore) List(ctx context.Context, userID string, scope MemoryScope, hostID string, limit int) ([]MemoryEntry, error) {
	if s == nil || s.DB == nil || strings.TrimSpace(userID) == "" || !validMemoryScope(scope) {
		return nil, ErrMemoryInvalid
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	now := time.Now().UTC()
	if s.Now != nil {
		now = s.Now().UTC()
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id,user_id,scope,host_id,project_id,task_id,memory_key,value,confidence,expires_at,created_at,updated_at FROM ai_memory_entries WHERE user_id=? AND scope=? AND (host_id=? OR ?='') AND (expires_at IS NULL OR expires_at='' OR expires_at>?) ORDER BY updated_at DESC LIMIT ?`, userID, scope, strings.TrimSpace(hostID), strings.TrimSpace(hostID), now.Format(time.RFC3339Nano), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]MemoryEntry, 0, limit)
	for rows.Next() {
		var item MemoryEntry
		var scopeValue, created, updated string
		var expires sql.NullString
		if err := rows.Scan(&item.ID, &item.UserID, &scopeValue, &item.HostID, &item.ProjectID, &item.TaskID, &item.Key, &item.Value, &item.Confidence, &expires, &created, &updated); err != nil {
			return nil, err
		}
		item.Scope = MemoryScope(scopeValue)
		item.ExpiresAt = parseMemoryTime(expires.String)
		item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *MemoryStore) Delete(ctx context.Context, userID, id string) error {
	if s == nil || s.DB == nil || strings.TrimSpace(userID) == "" || strings.TrimSpace(id) == "" {
		return ErrMemoryInvalid
	}
	_, err := s.DB.ExecContext(ctx, `DELETE FROM ai_memory_entries WHERE id=? AND user_id=?`, strings.TrimSpace(id), strings.TrimSpace(userID))
	return err
}

func validMemoryScope(scope MemoryScope) bool {
	switch scope {
	case MemoryConversation, MemoryUser, MemoryHost, MemoryProject, MemoryTask, MemoryDecision:
		return true
	default:
		return false
	}
}

func containsSensitiveMemory(value string) bool {
	lower := strings.ToLower(value)
	for _, marker := range []string{"password", "passwd", "token", "secret", "private_key", "private key", "api_key", "apikey", "authorization", "cookie", "credential"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func nullableTime(value *time.Time) any {
	if value == nil || value.IsZero() {
		return nil
	}
	return value.UTC().Format(time.RFC3339Nano)
}

func parseMemoryTime(value string) *time.Time {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return nil
	}
	return &parsed
}
