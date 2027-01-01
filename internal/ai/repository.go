package ai

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

func ensureSchema(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS ai_conversations (
		id TEXT PRIMARY KEY,
		title TEXT NOT NULL,
		user_id TEXT NOT NULL,
		default_host_id TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	);
	CREATE INDEX IF NOT EXISTS ai_conversations_user_updated ON ai_conversations(user_id, updated_at DESC);
	CREATE TABLE IF NOT EXISTS ai_messages (
		id TEXT PRIMARY KEY,
		conversation_id TEXT NOT NULL,
		role TEXT NOT NULL CHECK (role IN ('user','assistant','tool')),
		content TEXT NOT NULL,
        images_json TEXT NOT NULL DEFAULT '[]',
		model TEXT NOT NULL DEFAULT '',
		provider_id TEXT NOT NULL DEFAULT '',
		host_id TEXT NOT NULL DEFAULT '',
		context_type TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL,
		FOREIGN KEY (conversation_id) REFERENCES ai_conversations(id) ON DELETE CASCADE
	);
	CREATE INDEX IF NOT EXISTS ai_messages_conversation_created ON ai_messages(conversation_id, created_at, id);
	CREATE TABLE IF NOT EXISTS ai_usage_records (
		id TEXT PRIMARY KEY,
		conversation_id TEXT,
		message_id TEXT,
		provider_id TEXT NOT NULL DEFAULT '',
		model TEXT NOT NULL DEFAULT '',
		prompt_tokens INTEGER,
		completion_tokens INTEGER,
		total_tokens INTEGER,
		latency_ms INTEGER,
		streaming INTEGER NOT NULL DEFAULT 0,
		success INTEGER NOT NULL DEFAULT 0,
		error_code TEXT NOT NULL DEFAULT '',
		user_id TEXT NOT NULL,
		created_at TEXT NOT NULL
	);
CREATE INDEX IF NOT EXISTS ai_usage_user_created ON ai_usage_records(user_id, created_at);`)
	if err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `ALTER TABLE ai_messages ADD COLUMN images_json TEXT NOT NULL DEFAULT '[]'`); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
		return err
	}
	ensureUsagePurpose(ctx, db)
	return ensureCapabilitySchema(ctx, db)
}

// usagePurposeReady is set once ai_usage_records has its purpose column;
// until then usage is recorded without it, so a database that could not be
// changed keeps recording usage and answering.
var usagePurposeReady atomic.Bool

// ensureUsagePurpose adds the column that says what a call was for (plan
// A10): chat, task, fanout, summary, draft, case, probe. It never fails the
// caller.
func ensureUsagePurpose(ctx context.Context, db *sql.DB) {
	if db == nil {
		return
	}
	if _, err := db.ExecContext(ctx, `ALTER TABLE ai_usage_records ADD COLUMN purpose TEXT NOT NULL DEFAULT ''`); err != nil {
		lower := strings.ToLower(err.Error())
		if !strings.Contains(lower, "duplicate column") && !strings.Contains(lower, "already exists") {
			return
		}
	}
	for _, column := range []string{"cache_read_tokens", "cache_write_tokens"} {
		if _, err := db.ExecContext(ctx, "ALTER TABLE ai_usage_records ADD COLUMN "+column+" BIGINT NOT NULL DEFAULT 0"); err != nil {
			lower := strings.ToLower(err.Error())
			if !strings.Contains(lower, "duplicate column") && !strings.Contains(lower, "already exists") {
				return
			}
		}
	}
	usagePurposeReady.Store(true)
}

func createConversation(ctx context.Context, db *sql.DB, item Conversation) error {
	_, err := db.ExecContext(ctx, `INSERT INTO ai_conversations (id,title,user_id,default_host_id,created_at,updated_at) VALUES (?,?,?,?,?,?)`, item.ID, item.Title, item.UserID, item.DefaultHostID, formatTime(item.CreatedAt), formatTime(item.UpdatedAt))
	return err
}

func readConversation(row *sql.Row) (Conversation, error) {
	var item Conversation
	var created, updated string
	err := row.Scan(&item.ID, &item.Title, &item.UserID, &item.DefaultHostID, &created, &updated)
	if err != nil {
		return Conversation{}, err
	}
	item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return item, nil
}

func getConversation(ctx context.Context, db *sql.DB, userID, id string) (Conversation, error) {
	return readConversation(db.QueryRowContext(ctx, `SELECT id,title,user_id,default_host_id,created_at,updated_at FROM ai_conversations WHERE id=? AND user_id=?`, id, userID))
}

func listConversations(ctx context.Context, db *sql.DB, userID string, limit, offset int) ([]Conversation, int, error) {
	if limit < 1 || limit > 100 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	var total int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_conversations WHERE user_id=?`, userID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := db.QueryContext(ctx, `SELECT id,title,user_id,default_host_id,created_at,updated_at FROM ai_conversations WHERE user_id=? ORDER BY updated_at DESC,id DESC LIMIT ? OFFSET ?`, userID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := make([]Conversation, 0)
	for rows.Next() {
		var item Conversation
		var created, updated string
		if err := rows.Scan(&item.ID, &item.Title, &item.UserID, &item.DefaultHostID, &created, &updated); err != nil {
			return nil, 0, err
		}
		item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
		items = append(items, item)
	}
	return items, total, rows.Err()
}

func updateConversation(ctx context.Context, db *sql.DB, userID string, item Conversation) error {
	result, err := db.ExecContext(ctx, `UPDATE ai_conversations SET title=?,default_host_id=?,updated_at=? WHERE id=? AND user_id=?`, item.Title, item.DefaultHostID, formatTime(item.UpdatedAt), item.ID, userID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrNotFound
	}
	return nil
}

func deleteConversation(ctx context.Context, db *sql.DB, userID, id string) error {
	result, err := db.ExecContext(ctx, `DELETE FROM ai_conversations WHERE id=? AND user_id=?`, id, userID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrNotFound
	}
	return nil
}

func addMessage(ctx context.Context, db *sql.DB, userID, conversationID string, item Message) (Message, error) {
	message, _, err := addMessageIdempotent(ctx, db, userID, conversationID, item)
	return message, err
}

func addMessageIdempotent(ctx context.Context, db *sql.DB, userID, conversationID string, item Message) (Message, bool, error) {
	conversation, err := getConversation(ctx, db, userID, conversationID)
	if errors.Is(err, sql.ErrNoRows) {
		return Message{}, false, ErrNotFound
	}
	if err != nil {
		return Message{}, false, err
	}
	_ = conversation
	if item.ID == "" {
		item.ID = uuid.NewString()
	}
	if item.CreatedAt.IsZero() {
		item.CreatedAt = time.Now().UTC()
	}
	if !validImages(item.Images) || (len(item.Images) > 0 && item.Role != "user") {
		return Message{}, false, ErrInvalid
	}
	images, _ := json.Marshal(item.Images)
	if len(item.Images) == 0 {
		images = []byte("[]")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Message{}, false, err
	}
	defer tx.Rollback()
	// Lock the conversation before checking the total, including on PostgreSQL.
	if _, err = tx.ExecContext(ctx, `UPDATE ai_conversations SET updated_at=? WHERE id=? AND user_id=?`, formatTime(item.CreatedAt), conversationID, userID); err != nil {
		return Message{}, false, err
	}
	if len(item.Images) > 0 {
		var used int
		if err = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(LENGTH(images_json)),0) FROM ai_messages WHERE conversation_id=? AND id<>?`, conversationID, item.ID).Scan(&used); err != nil {
			return Message{}, false, err
		}
		if used+len(images) > maxConversationImageBytes {
			return Message{}, false, errorText("conversation screenshot capacity reached; start a new conversation")
		}
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO ai_messages (id,conversation_id,role,content,model,provider_id,host_id,context_type,created_at,images_json) VALUES (?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`, item.ID, conversationID, item.Role, item.Content, item.Model, item.ProviderID, item.HostID, item.ContextType, formatTime(item.CreatedAt), string(images))
	if err != nil {
		return Message{}, false, err
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return Message{}, false, err
	}
	if inserted == 0 {
		_ = tx.Rollback()
		existing, lookupErr := getMessageByID(ctx, db, userID, conversationID, item.ID)
		if lookupErr != nil {
			return Message{}, false, ErrDuplicateRequest
		}
		if existing.Role != item.Role || existing.Content != item.Content || !slices.Equal(existing.Images, item.Images) {
			return Message{}, false, ErrDuplicateRequest
		}
		return existing, false, nil
	}
	err = tx.Commit()
	if err != nil {
		return Message{}, false, err
	}
	item.ConversationID = conversationID
	return item, true, nil
}

func getMessageByID(ctx context.Context, db *sql.DB, userID, conversationID, id string) (Message, error) {
	if _, err := getConversation(ctx, db, userID, conversationID); errors.Is(err, sql.ErrNoRows) {
		return Message{}, ErrNotFound
	} else if err != nil {
		return Message{}, err
	}
	var item Message
	var created, images string
	err := db.QueryRowContext(ctx, `SELECT id,conversation_id,role,content,model,provider_id,host_id,context_type,created_at,images_json FROM ai_messages WHERE id=? AND conversation_id=?`, id, conversationID).Scan(&item.ID, &item.ConversationID, &item.Role, &item.Content, &item.Model, &item.ProviderID, &item.HostID, &item.ContextType, &created, &images)
	if err != nil {
		return Message{}, err
	}
	_ = json.Unmarshal([]byte(images), &item.Images)
	item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	return item, nil
}

func requestMessageID(userID, conversationID, requestID, role string) string {
	name := strings.Join([]string{"server-panel-ai-chat-v1", userID, conversationID, requestID, role}, "\x00")
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte(name)).String()
}

func listMessages(ctx context.Context, db *sql.DB, userID, conversationID string, limit, offset int) ([]Message, error) {
	if _, err := getConversation(ctx, db, userID, conversationID); errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	if limit < 1 || limit > 200 {
		limit = 100
	}
	query := `SELECT id,conversation_id,role,content,model,provider_id,host_id,context_type,created_at,images_json FROM ai_messages WHERE conversation_id=? ORDER BY created_at,id LIMIT ? OFFSET ?`
	latest := offset == LatestMessages
	if latest {
		// The newest rows, returned oldest first. A long conversation has
		// hundreds of tool rows; its first page is not what a reader (or the
		// model's history) needs.
		query = `SELECT id,conversation_id,role,content,model,provider_id,host_id,context_type,created_at,images_json FROM ai_messages WHERE conversation_id=? ORDER BY created_at DESC,id DESC LIMIT ? OFFSET ?`
		offset = 0
	} else if offset < 0 {
		offset = 0
	}
	rows, err := db.QueryContext(ctx, query, conversationID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]Message, 0)
	for rows.Next() {
		var item Message
		var created, images string
		if err := rows.Scan(&item.ID, &item.ConversationID, &item.Role, &item.Content, &item.Model, &item.ProviderID, &item.HostID, &item.ContextType, &created, &images); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(images), &item.Images)
		item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		items = append(items, item)
	}
	if latest {
		for left, right := 0, len(items)-1; left < right; left, right = left+1, right-1 {
			items[left], items[right] = items[right], items[left]
		}
	}
	return items, rows.Err()
}

// LatestMessages as an offset asks listMessages for the newest page.
const LatestMessages = -1

// chatMessages is every question and answer of a conversation, oldest first
// (tool rows skipped), for summaries; a summary built from the first page
// alone never saw the end of a long conversation.
func chatMessages(ctx context.Context, db *sql.DB, userID, conversationID string) ([]Message, error) {
	if _, err := getConversation(ctx, db, userID, conversationID); errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT id,conversation_id,role,content,model,provider_id,host_id,context_type,created_at FROM ai_messages WHERE conversation_id=? AND role IN ('user','assistant') ORDER BY created_at,id LIMIT 2000`, conversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]Message, 0)
	for rows.Next() {
		var item Message
		var created string
		if err := rows.Scan(&item.ID, &item.ConversationID, &item.Role, &item.Content, &item.Model, &item.ProviderID, &item.HostID, &item.ContextType, &created); err != nil {
			return nil, err
		}
		item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		items = append(items, item)
	}
	return items, rows.Err()
}

type usageRecord struct {
	CacheRead, CacheWrite                                           int64
	UserID, ConversationID, MessageID, ProviderID, Model, ErrorCode string
	// Purpose is what the call was for; empty is a chat turn.
	Purpose                                                string
	PromptTokens, CompletionTokens, TotalTokens, LatencyMS sql.NullInt64
	Streaming, Success                                     bool
	CreatedAt                                              time.Time
}

func recordUsage(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, item usageRecord) error {
	purpose := item.Purpose
	if purpose == "" {
		purpose = PurposeChat
	}
	if !usagePurposeReady.Load() {
		_, err := db.ExecContext(ctx, `INSERT INTO ai_usage_records (id,conversation_id,message_id,provider_id,model,prompt_tokens,completion_tokens,total_tokens,latency_ms,streaming,success,error_code,user_id,created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, uuid.NewString(), nullable(item.ConversationID), nullable(item.MessageID), item.ProviderID, item.Model, item.PromptTokens, item.CompletionTokens, item.TotalTokens, item.LatencyMS, boolInt(item.Streaming), boolInt(item.Success), item.ErrorCode, item.UserID, formatTime(item.CreatedAt))
		return err
	}
	_, err := db.ExecContext(ctx, `INSERT INTO ai_usage_records (id,conversation_id,message_id,provider_id,model,prompt_tokens,completion_tokens,total_tokens,latency_ms,streaming,success,error_code,user_id,created_at,purpose,cache_read_tokens,cache_write_tokens) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, uuid.NewString(), nullable(item.ConversationID), nullable(item.MessageID), item.ProviderID, item.Model, item.PromptTokens, item.CompletionTokens, item.TotalTokens, item.LatencyMS, boolInt(item.Streaming), boolInt(item.Success), item.ErrorCode, item.UserID, formatTime(item.CreatedAt), purpose, item.CacheRead, item.CacheWrite)
	return err
}

func usageSummary(ctx context.Context, db *sql.DB, userID string, from time.Time) (UsageSummary, error) {
	var item UsageSummary
	err := db.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(CASE WHEN success=1 THEN 1 ELSE 0 END),0),COALESCE(SUM(CASE WHEN total_tokens IS NULL THEN 0 ELSE total_tokens END),0),COALESCE(AVG(CASE WHEN latency_ms IS NULL THEN NULL ELSE latency_ms END),0) FROM ai_usage_records WHERE user_id=? AND created_at>=?`, userID, formatTime(from)).Scan(&item.Requests, &item.Successes, &item.KnownTokens, &item.AvgLatency)
	return item, err
}

func nullable(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}
func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

// formatTime is fixed width, so stored times sort as text in time order
// (RFC3339Nano drops trailing zeros: ".1Z" would sort after ".12Z").
func formatTime(value time.Time) string {
	return value.UTC().Format("2006-01-02T15:04:05.000000000Z07:00")
}

// dropLastTurn deletes the conversation's last user message and everything
// after it when that message is content. It is best-effort: a failure keeps
// both answers, which the transcript still shows correctly.
func dropLastTurn(ctx context.Context, db *sql.DB, userID, conversationID, content string) {
	if _, err := getConversation(ctx, db, userID, conversationID); err != nil {
		return
	}
	rows, err := db.QueryContext(ctx, `SELECT id,role,content FROM ai_messages WHERE conversation_id=? ORDER BY created_at DESC,id DESC LIMIT 80`, conversationID)
	if err != nil {
		return
	}
	var ids []string
	found := false
	for rows.Next() {
		var id, role, text string
		if rows.Scan(&id, &role, &text) != nil {
			break
		}
		ids = append(ids, id)
		if role == "user" {
			found = text == content
			break
		}
	}
	_ = rows.Close()
	if !found {
		return
	}
	for _, id := range ids {
		_, _ = db.ExecContext(ctx, `DELETE FROM ai_messages WHERE id=? AND conversation_id=?`, id, conversationID)
	}
}
