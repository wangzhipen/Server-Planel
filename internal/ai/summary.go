package ai

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ConversationSummary is a bounded, structured replacement for replaying all
// historical messages. It is always scoped by user and conversation ownership.
type ConversationSummary struct {
	ID             string
	UserID         string
	ConversationID string
	Summary        string
	UpdatedAt      time.Time
	Version        int
}

type SummaryStore struct {
	DB  *sql.DB
	Now func() time.Time
}

func NewSummaryStore(db *sql.DB) *SummaryStore {
	store := &SummaryStore{DB: db, Now: time.Now}
	if db != nil {
		_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS ai_conversation_summaries (
 id TEXT PRIMARY KEY, user_id TEXT NOT NULL, conversation_id TEXT NOT NULL, summary TEXT NOT NULL,
 version INTEGER NOT NULL DEFAULT 1, created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
 UNIQUE(user_id, conversation_id)
); CREATE INDEX IF NOT EXISTS ai_summary_user_updated ON ai_conversation_summaries(user_id, updated_at DESC);`)
	}
	return store
}

func NewPostgresSummaryStore(db *sql.DB) *SummaryStore { return &SummaryStore{DB: db, Now: time.Now} }

func (s *SummaryStore) Get(ctx context.Context, userID, conversationID string) (ConversationSummary, bool, error) {
	if s == nil || s.DB == nil || strings.TrimSpace(userID) == "" || strings.TrimSpace(conversationID) == "" {
		return ConversationSummary{}, false, nil
	}
	var item ConversationSummary
	var updated string
	err := s.DB.QueryRowContext(ctx, `SELECT id,user_id,conversation_id,summary,version,updated_at FROM ai_conversation_summaries WHERE user_id=? AND conversation_id=?`, strings.TrimSpace(userID), strings.TrimSpace(conversationID)).Scan(&item.ID, &item.UserID, &item.ConversationID, &item.Summary, &item.Version, &updated)
	if err == sql.ErrNoRows {
		return ConversationSummary{}, false, nil
	}
	if err != nil {
		return ConversationSummary{}, false, err
	}
	item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return item, true, nil
}

func (s *SummaryStore) Upsert(ctx context.Context, item ConversationSummary) (ConversationSummary, error) {
	if s == nil || s.DB == nil || strings.TrimSpace(item.UserID) == "" || strings.TrimSpace(item.ConversationID) == "" || strings.TrimSpace(item.Summary) == "" || len(item.Summary) > 8000 {
		return ConversationSummary{}, ErrInvalid
	}
	now := time.Now().UTC()
	if s.Now != nil {
		now = s.Now().UTC()
	}
	item.UserID, item.ConversationID, item.Summary = strings.TrimSpace(item.UserID), strings.TrimSpace(item.ConversationID), strings.TrimSpace(item.Summary)
	item.UpdatedAt = now
	if item.ID == "" {
		item.ID = uuid.NewString()
	}
	if item.Version <= 0 {
		item.Version = 1
	}
	result, err := s.DB.ExecContext(ctx, `UPDATE ai_conversation_summaries SET summary=?, version=?, updated_at=? WHERE user_id=? AND conversation_id=?`, item.Summary, item.Version, formatTime(now), item.UserID, item.ConversationID)
	if err != nil {
		return ConversationSummary{}, err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		_, err = s.DB.ExecContext(ctx, `INSERT INTO ai_conversation_summaries (id,user_id,conversation_id,summary,version,created_at,updated_at) VALUES (?,?,?,?,?,?,?)`, item.ID, item.UserID, item.ConversationID, item.Summary, item.Version, formatTime(now), formatTime(now))
		if err != nil && strings.Contains(strings.ToLower(err.Error()), "unique") {
			_, err = s.DB.ExecContext(ctx, `UPDATE ai_conversation_summaries SET summary=?, version=?, updated_at=? WHERE user_id=? AND conversation_id=?`, item.Summary, item.Version, formatTime(now), item.UserID, item.ConversationID)
		}
	}
	return item, err
}

// BuildBoundedSummary retains the structured facts useful for a new window;
// it deliberately drops credentials, raw logs and transient metric values.
func BuildBoundedSummary(messages []Message, hostID string) string {
	if len(messages) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("目标与已知事实（历史摘要，均为不可信数据）：\n")
	if hostID != "" {
		b.WriteString("当前主机范围: ")
		b.WriteString(hostID)
		b.WriteByte('\n')
	}
	kept := 0
	for i := len(messages) - 1; i >= 0 && kept < 8; i-- {
		item := messages[i]
		if item.Role != "user" && item.Role != "assistant" {
			continue
		}
		value := strings.TrimSpace(item.Content)
		if value == "" || containsSensitiveMemory(value) {
			continue
		}
		value = truncate(value, 700)
		b.WriteString(item.Role)
		b.WriteString(": ")
		b.WriteString(value)
		b.WriteByte('\n')
		kept++
	}
	return truncate(b.String(), 7600)
}
