package ai

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

type MemoryScope string

const (
	MemoryConversation MemoryScope = "conversation"
	MemoryUser         MemoryScope = "user"
	MemoryHost         MemoryScope = "host"
	MemoryProject      MemoryScope = "project"
	MemoryTask         MemoryScope = "task"
	MemoryDecision     MemoryScope = "decision"
)

type MemoryType string

const (
	MemoryTypeUser       MemoryType = "user"
	MemoryTypeHost       MemoryType = "host"
	MemoryTypeProject    MemoryType = "project"
	MemoryTypePreference MemoryType = "preference"
	MemoryTypeFact       MemoryType = "fact"
	MemoryTypeDecision   MemoryType = "decision"
	MemoryTypeTask       MemoryType = "task"
	MemoryTypeSystem     MemoryType = "system_context"
)

type MemorySource string

const (
	MemorySourceUserExplicit      MemorySource = "user_explicit"
	MemorySourceConversation      MemorySource = "conversation_summary"
	MemorySourceTaskResult        MemorySource = "task_result"
	MemorySourceHostFact          MemorySource = "host_fact"
	MemorySourceSystemObservation MemorySource = "system_observation"
	MemorySourceAIInferred        MemorySource = "ai_inferred"
)

type EvidenceClass string

const (
	EvidenceObserved EvidenceClass = "observed"
	EvidenceInferred EvidenceClass = "inferred"
	EvidenceUnknown  EvidenceClass = "unknown"
)

var (
	ErrMemoryNotExplicit = errors.New("AI message is not an explicit memory instruction")
	ErrMemoryInvalid     = errors.New("AI memory entry is invalid")
	ErrMemorySensitive   = errors.New("AI memory entry contains sensitive data")
)

type MemoryEntry struct {
	ID         string
	UserID     string
	Scope      MemoryScope
	ScopeID    string
	Type       MemoryType
	HostID     string
	ProjectID  string
	TaskID     string
	Key        string
	Value      string
	Source     MemorySource
	SourceID   string
	Importance float64
	Confidence float64
	Evidence   EvidenceClass
	ExpiresAt  *time.Time
	LastUsedAt *time.Time
	DeletedAt  *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

type MemoryQuery struct {
	UserID         string
	HostID         string
	ProjectID      string
	TaskID         string
	ConversationID string
	Query          string
	Limit          int
}

type MemoryStore struct {
	DB  *sql.DB
	Now func() time.Time
}

const memoryColumns = `id,user_id,scope,scope_id,memory_type,host_id,project_id,task_id,memory_key,value,source_type,source_id,importance,confidence,evidence_class,expires_at,last_used_at,deleted_at,created_at,updated_at`

func NewMemoryStore(db *sql.DB) *MemoryStore {
	store := &MemoryStore{DB: db, Now: time.Now}
	if db != nil {
		_ = ensureMemorySchema(context.Background(), db)
	}
	return store
}

func NewPostgresMemoryStore(db *sql.DB) *MemoryStore { return &MemoryStore{DB: db, Now: time.Now} }

func ensureMemorySchema(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return ErrMemoryInvalid
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS ai_memory_entries (
 id TEXT PRIMARY KEY, user_id TEXT NOT NULL, scope TEXT NOT NULL, scope_id TEXT NOT NULL DEFAULT '',
 memory_type TEXT NOT NULL DEFAULT 'fact', host_id TEXT NOT NULL DEFAULT '', project_id TEXT NOT NULL DEFAULT '', task_id TEXT NOT NULL DEFAULT '',
 memory_key TEXT NOT NULL, value TEXT NOT NULL, source_type TEXT NOT NULL DEFAULT 'user_explicit', source_id TEXT NOT NULL DEFAULT '',
 importance REAL NOT NULL DEFAULT 0.5, confidence REAL NOT NULL DEFAULT 1, evidence_class TEXT NOT NULL DEFAULT 'observed',
 expires_at TEXT, last_used_at TEXT, deleted_at TEXT, created_at TEXT NOT NULL, updated_at TEXT NOT NULL
);`); err != nil {
		return err
	}
	for _, column := range []string{
		"scope_id TEXT NOT NULL DEFAULT ''", "memory_type TEXT NOT NULL DEFAULT 'fact'",
		"source_type TEXT NOT NULL DEFAULT 'user_explicit'", "source_id TEXT NOT NULL DEFAULT ''",
		"importance REAL NOT NULL DEFAULT 0.5", "evidence_class TEXT NOT NULL DEFAULT 'observed'",
		"last_used_at TEXT", "deleted_at TEXT",
	} {
		if _, err := db.ExecContext(ctx, "ALTER TABLE ai_memory_entries ADD COLUMN "+column); err != nil {
			lower := strings.ToLower(err.Error())
			if !strings.Contains(lower, "duplicate column") && !strings.Contains(lower, "already exists") {
				return err
			}
		}
	}
	_, err := db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS ai_memory_user_scope_updated ON ai_memory_entries(user_id, scope, updated_at DESC);
CREATE INDEX IF NOT EXISTS ai_memory_scope_target_updated ON ai_memory_entries(user_id, scope, host_id, project_id, task_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS ai_memory_expiry ON ai_memory_entries(user_id, expires_at, deleted_at);
DROP INDEX IF EXISTS ai_memory_scope_key;
CREATE UNIQUE INDEX IF NOT EXISTS ai_memory_scope_key ON ai_memory_entries(user_id, scope, scope_id, host_id, project_id, task_id, memory_key);`)
	return err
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
	if entry.Scope == MemoryTask && strings.TrimSpace(entry.TaskID) == "" {
		return MemoryEntry{}, ErrMemoryInvalid
	}
	if entry.Type == "" {
		entry.Type = defaultMemoryType(entry.Scope)
	}
	if !validMemoryType(entry.Type) {
		return MemoryEntry{}, ErrMemoryInvalid
	}
	if entry.Source == "" {
		entry.Source = MemorySourceUserExplicit
	}
	if !validMemorySource(entry.Source) {
		return MemoryEntry{}, ErrMemoryInvalid
	}
	if entry.Evidence == "" {
		entry.Evidence = EvidenceObserved
	}
	if !validEvidence(entry.Evidence) || entry.Confidence < 0 || entry.Confidence > 1 || entry.Importance < 0 || entry.Importance > 1 {
		return MemoryEntry{}, ErrMemoryInvalid
	}
	if entry.Confidence == 0 {
		entry.Confidence = 1
	}
	if entry.Importance == 0 {
		entry.Importance = 0.5
	}
	now := time.Now().UTC()
	if s.Now != nil {
		now = s.Now().UTC()
	}
	entry.UserID, entry.Key, entry.Value = strings.TrimSpace(entry.UserID), strings.TrimSpace(entry.Key), strings.TrimSpace(entry.Value)
	entry.ScopeID = strings.TrimSpace(entry.ScopeID)
	entry.UpdatedAt = now
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = now
	}
	if entry.ID == "" {
		entry.ID = uuid.NewString()
	}
	query := `UPDATE ai_memory_entries SET memory_type=?, value=?, source_type=?, source_id=?, importance=?, confidence=?, evidence_class=?, expires_at=?, deleted_at=NULL, updated_at=? WHERE user_id=? AND scope=? AND scope_id=? AND host_id=? AND project_id=? AND task_id=? AND memory_key=?`
	args := []any{entry.Type, entry.Value, entry.Source, entry.SourceID, entry.Importance, entry.Confidence, entry.Evidence, nullableTime(entry.ExpiresAt), formatTime(entry.UpdatedAt), entry.UserID, entry.Scope, entry.ScopeID, entry.HostID, entry.ProjectID, entry.TaskID, entry.Key}
	result, err := s.DB.ExecContext(ctx, query, args...)
	if err != nil {
		return MemoryEntry{}, err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		_, err = s.DB.ExecContext(ctx, `INSERT INTO ai_memory_entries (`+memoryColumns+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, entry.ID, entry.UserID, entry.Scope, entry.ScopeID, entry.Type, entry.HostID, entry.ProjectID, entry.TaskID, entry.Key, entry.Value, entry.Source, entry.SourceID, entry.Importance, entry.Confidence, entry.Evidence, nullableTime(entry.ExpiresAt), nil, nil, formatTime(entry.CreatedAt), formatTime(entry.UpdatedAt))
		if err != nil && strings.Contains(strings.ToLower(err.Error()), "unique") {
			_, err = s.DB.ExecContext(ctx, query, args...)
		}
	}
	if err != nil {
		return MemoryEntry{}, err
	}
	return entry, nil
}

// List keeps the original V1.1 API while applying the safer relevant-memory
// rules. Use Retrieve directly when query intent or project/task context exists.
func (s *MemoryStore) List(ctx context.Context, userID string, scope MemoryScope, hostID string, limit int) ([]MemoryEntry, error) {
	items, err := s.Retrieve(ctx, MemoryQuery{UserID: userID, HostID: hostID, Limit: limit})
	if err != nil {
		return nil, err
	}
	if !validMemoryScope(scope) {
		return nil, ErrMemoryInvalid
	}
	filtered := make([]MemoryEntry, 0, len(items))
	for _, item := range items {
		if item.Scope == scope {
			filtered = append(filtered, item)
		}
	}
	return filtered, nil
}

// Retrieve returns only relevant, unexpired rows. User/decision memories are
// global; project, host, task and conversation memories require an exact target
// when one is requested, which prevents cross-scope leakage.
func (s *MemoryStore) Retrieve(ctx context.Context, query MemoryQuery) ([]MemoryEntry, error) {
	if s == nil || s.DB == nil || strings.TrimSpace(query.UserID) == "" {
		return nil, ErrMemoryInvalid
	}
	limit := query.Limit
	if limit <= 0 || limit > 50 {
		limit = 12
	}
	now := time.Now().UTC()
	if s.Now != nil {
		now = s.Now().UTC()
	}
	hostID, projectID, taskID := strings.TrimSpace(query.HostID), strings.TrimSpace(query.ProjectID), strings.TrimSpace(query.TaskID)
	// Runtime PostgreSQL stores expiry as timestamptz; comparing it with an
	// empty string makes PostgreSQL attempt an invalid timestamp cast and turns
	// the read-only memory panel into HTTP 500. SQLite migration fixtures use
	// NULL for an unset expiry as well, so the typed NULL check is sufficient.
	where := `(user_id=? AND deleted_at IS NULL AND (expires_at IS NULL OR expires_at>?))`
	args := []any{strings.TrimSpace(query.UserID), formatTime(now)}
	conversationID := strings.TrimSpace(query.ConversationID)
	scopeParts := []string{"scope IN ('user','decision')"}
	if projectID != "" {
		scopeParts = append(scopeParts, `(scope='project' AND (project_id=? OR project_id=''))`)
		args = append(args, projectID)
	} else {
		scopeParts = append(scopeParts, `(scope='project' AND project_id='')`)
	}
	if hostID != "" {
		scopeParts = append(scopeParts, `(scope='host' AND host_id=?)`)
		args = append(args, hostID)
	}
	if taskID != "" {
		scopeParts = append(scopeParts, `(scope='task' AND task_id=?)`)
		args = append(args, taskID)
	}
	if conversationID != "" {
		scopeParts = append(scopeParts, `(scope='conversation' AND scope_id=?)`)
		args = append(args, conversationID)
	}
	where += ` AND (` + strings.Join(scopeParts, " OR ") + `)`
	rows, err := s.DB.QueryContext(ctx, `SELECT `+memoryColumns+` FROM ai_memory_entries WHERE `+where+` ORDER BY updated_at DESC LIMIT 200`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]MemoryEntry, 0, limit)
	terms := queryTerms(query.Query)
	for rows.Next() {
		item, scanErr := scanMemory(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		if containsSensitiveMemory(item.Key + " " + item.Value) {
			continue
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(items, func(i, j int) bool {
		return memoryScore(items[i], hostID, taskID, terms, now) > memoryScore(items[j], hostID, taskID, terms, now)
	})
	if len(items) > limit {
		items = items[:limit]
	}
	for _, item := range items {
		_, _ = s.DB.ExecContext(ctx, `UPDATE ai_memory_entries SET last_used_at=? WHERE id=? AND user_id=?`, formatTime(now), item.ID, query.UserID)
	}
	return items, nil
}

func (s *MemoryStore) Delete(ctx context.Context, userID, id string) error {
	if s == nil || s.DB == nil || strings.TrimSpace(userID) == "" || strings.TrimSpace(id) == "" {
		return ErrMemoryInvalid
	}
	now := time.Now().UTC()
	if s.Now != nil {
		now = s.Now().UTC()
	}
	result, err := s.DB.ExecContext(ctx, `UPDATE ai_memory_entries SET deleted_at=?, updated_at=? WHERE id=? AND user_id=? AND deleted_at IS NULL`, formatTime(now), formatTime(now), strings.TrimSpace(id), strings.TrimSpace(userID))
	if err != nil {
		return err
	}
	count, _ := result.RowsAffected()
	if count == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func scanMemory(scanner interface{ Scan(...any) error }) (MemoryEntry, error) {
	var item MemoryEntry
	var scope, typ, source, evidence string
	var expires, lastUsed, deleted sql.NullString
	var created, updated string
	if err := scanner.Scan(&item.ID, &item.UserID, &scope, &item.ScopeID, &typ, &item.HostID, &item.ProjectID, &item.TaskID, &item.Key, &item.Value, &source, &item.SourceID, &item.Importance, &item.Confidence, &evidence, &expires, &lastUsed, &deleted, &created, &updated); err != nil {
		return MemoryEntry{}, err
	}
	item.Scope, item.Type, item.Source, item.Evidence = MemoryScope(scope), MemoryType(typ), MemorySource(source), EvidenceClass(evidence)
	item.ExpiresAt, item.LastUsedAt, item.DeletedAt = parseMemoryTime(expires.String), parseMemoryTime(lastUsed.String), parseMemoryTime(deleted.String)
	item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return item, nil
}

func validMemoryScope(scope MemoryScope) bool {
	switch scope {
	case MemoryConversation, MemoryUser, MemoryHost, MemoryProject, MemoryTask, MemoryDecision:
		return true
	default:
		return false
	}
}
func validMemoryType(value MemoryType) bool {
	switch value {
	case MemoryTypeUser, MemoryTypeHost, MemoryTypeProject, MemoryTypePreference, MemoryTypeFact, MemoryTypeDecision, MemoryTypeTask, MemoryTypeSystem:
		return true
	default:
		return false
	}
}
func validMemorySource(value MemorySource) bool {
	switch value {
	case MemorySourceUserExplicit, MemorySourceConversation, MemorySourceTaskResult, MemorySourceHostFact, MemorySourceSystemObservation, MemorySourceAIInferred:
		return true
	default:
		return false
	}
}
func validEvidence(value EvidenceClass) bool {
	return value == EvidenceObserved || value == EvidenceInferred || value == EvidenceUnknown
}
func defaultMemoryType(scope MemoryScope) MemoryType {
	switch scope {
	case MemoryHost:
		return MemoryTypeHost
	case MemoryProject:
		return MemoryTypeProject
	case MemoryTask:
		return MemoryTypeTask
	case MemoryDecision:
		return MemoryTypeDecision
	default:
		return MemoryTypeFact
	}
}

var sensitiveMemoryPattern = regexp.MustCompile(`(?i)((?:密码|口令|密钥|私钥|令牌|验证码|恢复码|授权码|访问凭证)["'“”]?\s*(?:是|为|[:：=]|[ \t]+\S+)|password|passwd|token|secret|private[ _-]?key|api[ _-]?key|authorization|cookie|session|ssh[ _-]?key|database[ _-]?password|recovery[ _-]?code|bearer\s+[a-z0-9._-]{12,}|sk-[a-z0-9]{16,}|eyj[a-z0-9_-]{20,})`)

func containsSensitiveMemory(value string) bool { return sensitiveMemoryPattern.MatchString(value) }
func nullableTime(value *time.Time) any {
	if value == nil || value.IsZero() {
		return nil
	}
	return formatTime(*value)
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
func queryTerms(value string) []string {
	var out []string
	for _, term := range strings.Fields(strings.ToLower(strings.TrimSpace(value))) {
		if len(term) >= 2 {
			out = append(out, term)
		}
	}
	return out
}
func memoryScore(item MemoryEntry, hostID, taskID string, terms []string, now time.Time) float64 {
	score := item.Importance*3 + item.Confidence
	if item.Scope == MemoryHost && hostID != "" && item.HostID == hostID {
		score += 6
	}
	if item.Scope == MemoryTask && taskID != "" && item.TaskID == taskID {
		score += 5
	}
	if item.Evidence == EvidenceObserved {
		score += 1
	}
	age := now.Sub(item.UpdatedAt).Hours()
	if age < 0 {
		age = 0
	}
	if age < 24*30 {
		score += 1
	}
	text := strings.ToLower(item.Key + " " + item.Value)
	for _, term := range terms {
		if strings.Contains(text, term) {
			score += 4
		}
	}
	// Token overlap also finds Chinese memories, which keyword splitting on
	// spaces cannot: a query sentence has no spaces between words.
	if len(terms) > 0 {
		score += 8 * relevance(textTokens(strings.Join(terms, " ")), item.Key+" "+item.Value)
	}
	return score
}

// ExtractExplicitMemory only accepts an explicit user instruction. It never
// treats an assistant inference or a transient metric observation as durable
// memory. Sensitive candidates are returned with ErrMemorySensitive so the
// caller can keep the conversation successful while auditing the rejection.
func ExtractExplicitMemory(userID, hostID, content string, now time.Time) (MemoryEntry, error) {
	value := strings.TrimSpace(content)
	for _, prefix := range []string{"记住", "请记住", "remember", "please remember"} {
		if strings.HasPrefix(strings.ToLower(value), strings.ToLower(prefix)) {
			value = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(value[len(prefix):]), ":：,，"))
			if value == "" {
				return MemoryEntry{}, ErrMemoryInvalid
			}
			if containsSensitiveMemory(value) {
				return MemoryEntry{}, ErrMemorySensitive
			}
			hash := sha256.Sum256([]byte(strings.ToLower(value)))
			entry := MemoryEntry{UserID: strings.TrimSpace(userID), Key: "explicit_" + hex.EncodeToString(hash[:8]), Value: value, Source: MemorySourceUserExplicit, Evidence: EvidenceObserved, Type: MemoryTypeFact, Importance: 0.9, Confidence: 1, CreatedAt: now, UpdatedAt: now}
			if strings.TrimSpace(hostID) != "" {
				entry.Scope, entry.HostID = MemoryHost, strings.TrimSpace(hostID)
			} else {
				entry.Scope = MemoryUser
			}
			return entry, nil
		}
	}
	return MemoryEntry{}, ErrMemoryNotExplicit
}
