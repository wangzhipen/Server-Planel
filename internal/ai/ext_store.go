package ai

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// The tables below back features added after the PostgreSQL schema contract
// was frozen at version 27: confirmations that survive a restart, AI
// automation settings and reports, MCP access tokens and external MCP
// servers. Like the probe and security stores they are created once at
// startup, never on a request path.
var extensionTables = []string{
	// ai_waiting_actions replaced ai_pending_actions (plan A2): a change waits
	// up to a day, is listed by id in "waiting for me" and is announced once.
	`CREATE TABLE IF NOT EXISTS ai_waiting_actions (id TEXT PRIMARY KEY, token_hash TEXT NOT NULL UNIQUE, user_id TEXT NOT NULL, role TEXT NOT NULL, host_id TEXT NOT NULL, tool TEXT NOT NULL, arguments TEXT NOT NULL, summary TEXT NOT NULL, risk TEXT NOT NULL, undo TEXT NOT NULL, conversation_id TEXT NOT NULL, created_at TEXT NOT NULL, expires_at TEXT NOT NULL, notified_at TEXT NOT NULL)`,
	`CREATE INDEX IF NOT EXISTS ai_waiting_actions_user ON ai_waiting_actions (user_id, created_at)`,
	`CREATE TABLE IF NOT EXISTS ai_settings (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS ai_reports (id TEXT PRIMARY KEY, kind TEXT NOT NULL, created_at TEXT NOT NULL, data TEXT NOT NULL)`,
	`CREATE INDEX IF NOT EXISTS ai_reports_created ON ai_reports (created_at)`,
	`CREATE TABLE IF NOT EXISTS ai_mcp_tokens (id TEXT PRIMARY KEY, token_hash TEXT NOT NULL, user_id TEXT NOT NULL, data TEXT NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS ai_mcp_servers (id TEXT PRIMARY KEY, data TEXT NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS ai_usage_cache (created_at TEXT NOT NULL, cached_tokens BIGINT NOT NULL)`,
	`CREATE INDEX IF NOT EXISTS ai_usage_cache_created ON ai_usage_cache (created_at)`,
	`CREATE TABLE IF NOT EXISTS ai_projects (id TEXT PRIMARY KEY, user_id TEXT NOT NULL, name TEXT NOT NULL, title TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL, UNIQUE (user_id, name))`,
	`CREATE TABLE IF NOT EXISTS ai_project_files (project_id TEXT NOT NULL, path TEXT NOT NULL, content TEXT NOT NULL, PRIMARY KEY (project_id, path))`,
}

// extensionColumn is a column added to an extension table after it shipped.
type extensionColumn struct{ table, definition string }

// extensionColumns are added (once) after the tables are created.
var extensionColumns []extensionColumn

// EnsureExtensionSchema creates the extension tables. The panel calls it
// once at startup; the SQLite test constructor calls it from ensureSchema.
func EnsureExtensionSchema(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return ErrUnavailable
	}
	for _, statement := range extensionTables {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	for _, column := range extensionColumns {
		if _, err := db.ExecContext(ctx, "ALTER TABLE "+column.table+" ADD COLUMN "+column.definition); err != nil {
			lower := strings.ToLower(err.Error())
			if !strings.Contains(lower, "duplicate column") && !strings.Contains(lower, "already exists") {
				return err
			}
		}
	}
	// The panel on PostgreSQL gets the usage purpose column here.
	ensureUsagePurpose(ctx, db)
	return nil
}

// SetExtensionsReady records that EnsureExtensionSchema succeeded, so the
// features that depend on those tables switch on.
func (s *Service) SetExtensionsReady(ready bool) {
	if s != nil {
		s.extReady = ready
	}
}

func (s *Service) extensions() bool { return s != nil && s.db != nil && s.extReady }

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return hex.EncodeToString(sum[:])
}

// Setting reads one JSON setting into target; a missing key leaves target
// untouched.
func (s *Service) Setting(ctx context.Context, key string, target any) error {
	if !s.extensions() {
		return ErrUnavailable
	}
	var value string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM ai_settings WHERE key=?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(value), target)
}

func (s *Service) SetSetting(ctx context.Context, key string, value any) error {
	if !s.extensions() {
		return ErrUnavailable
	}
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO ai_settings (key,value) VALUES (?,?) ON CONFLICT (key) DO UPDATE SET value=excluded.value`, key, string(data))
	return err
}

// Report is one stored automation result: an alert analysis or a scheduled
// inspection.
type Report struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"` // incident | inspection
	Title     string    `json:"title"`
	HostID    string    `json:"hostId,omitempty"`
	Source    string    `json:"source,omitempty"`
	Status    string    `json:"status"` // success | failed
	Summary   string    `json:"summary,omitempty"`
	Content   string    `json:"content"`
	Error     string    `json:"error,omitempty"`
	Tokens    int64     `json:"tokens,omitempty"`
	Tools     []string  `json:"tools,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	ElapsedMS int64     `json:"elapsedMs,omitempty"`
	// Feedback is the administrator's verdict ("useful" | "wrong") with an
	// optional note; later analyses of the same alert see it.
	Feedback     string `json:"feedback,omitempty"`
	FeedbackNote string `json:"feedbackNote,omitempty"`
	FeedbackBy   string `json:"feedbackBy,omitempty"`
	// Findings are the problems the run found, one row each (plan I10).
	Findings []Finding `json:"findings,omitempty"`
}

// Finding is one problem in a report: what, how bad, on which host, the
// evidence, the fix and where in the panel to look.
type Finding struct {
	Title    string `json:"title"`
	Severity string `json:"severity"`
	HostID   string `json:"hostId,omitempty"`
	Evidence string `json:"evidence,omitempty"`
	Fix      string `json:"fix,omitempty"`
	Link     string `json:"link,omitempty"`
}

const reportRetention = 90 * 24 * time.Hour

func (s *Service) SaveReport(ctx context.Context, report Report) (Report, error) {
	if !s.extensions() {
		return Report{}, ErrUnavailable
	}
	if report.ID == "" {
		report.ID = uuidString()
	}
	if report.CreatedAt.IsZero() {
		report.CreatedAt = s.cfg.Now().UTC()
	}
	data, err := json.Marshal(report)
	if err != nil {
		return Report{}, err
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO ai_reports (id,kind,created_at,data) VALUES (?,?,?,?) ON CONFLICT (id) DO UPDATE SET data=excluded.data`, report.ID, report.Kind, formatTime(report.CreatedAt), string(data)); err != nil {
		return Report{}, err
	}
	// Case write-ups are kept records; only automation output ages out.
	_, _ = s.db.ExecContext(ctx, `DELETE FROM ai_reports WHERE created_at < ? AND kind <> 'case'`, formatTime(s.cfg.Now().Add(-reportRetention)))
	return report, nil
}

func (s *Service) Reports(ctx context.Context, kind string, limit int) ([]Report, error) {
	if !s.extensions() {
		return []Report{}, nil
	}
	if limit < 1 || limit > 200 {
		limit = 50
	}
	query, args := `SELECT data FROM ai_reports ORDER BY created_at DESC LIMIT ?`, []any{limit}
	if kind != "" {
		query, args = `SELECT data FROM ai_reports WHERE kind=? ORDER BY created_at DESC LIMIT ?`, []any{kind, limit}
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Report{}
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		var item Report
		if json.Unmarshal([]byte(data), &item) == nil {
			items = append(items, item)
		}
	}
	return items, rows.Err()
}

func (s *Service) Report(ctx context.Context, id string) (Report, error) {
	if !s.extensions() {
		return Report{}, ErrNotFound
	}
	var data string
	if err := s.db.QueryRowContext(ctx, `SELECT data FROM ai_reports WHERE id=?`, id).Scan(&data); err != nil {
		return Report{}, ErrNotFound
	}
	var item Report
	return item, json.Unmarshal([]byte(data), &item)
}

// SetReportFeedback records whether a report was useful or wrong.
func (s *Service) SetReportFeedback(ctx context.Context, id, feedback, note, by string) (Report, error) {
	if feedback != "useful" && feedback != "wrong" && feedback != "" {
		return Report{}, ErrInvalid
	}
	report, err := s.Report(ctx, id)
	if err != nil {
		return Report{}, err
	}
	report.Feedback, report.FeedbackNote, report.FeedbackBy = feedback, clipRunes(strings.TrimSpace(note), 500), by
	if feedback == "" {
		report.FeedbackNote, report.FeedbackBy = "", ""
	}
	return s.SaveReport(ctx, report)
}

// FeedbackFor returns the most recent reports of an alert with this title
// that an administrator judged, newest first (at most three).
func (s *Service) FeedbackFor(ctx context.Context, title string) []Report {
	items, err := s.Reports(ctx, "incident", 200)
	if err != nil {
		return nil
	}
	out := []Report{}
	for _, item := range items {
		if item.Feedback != "" && item.Title == title {
			out = append(out, item)
			if len(out) == 3 {
				break
			}
		}
	}
	return out
}

func (s *Service) DeleteReport(ctx context.Context, id string) error {
	if !s.extensions() {
		return ErrUnavailable
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM ai_reports WHERE id=?`, id)
	return err
}

// UpdateSetting retries a pure JSON mutation against the latest stored value.
// The callback must have no side effects: competing writers may make it run again.
func (s *Service) UpdateSetting(ctx context.Context, key string, change func(json.RawMessage) (any, error)) error {
	if !s.extensions() {
		return ErrUnavailable
	}
	for attempt := 0; attempt < 5; attempt++ {
		var original string
		if err := s.db.QueryRowContext(ctx, `SELECT value FROM ai_settings WHERE key=?`, key).Scan(&original); err != nil {
			return err
		}
		next, err := change(json.RawMessage(original))
		if err != nil {
			return err
		}
		encoded, err := json.Marshal(next)
		if err != nil {
			return err
		}
		result, err := s.db.ExecContext(ctx, `UPDATE ai_settings SET value=? WHERE key=? AND value=?`, string(encoded), key, original)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count == 1 {
			return nil
		}
	}
	return ErrDuplicateRequest
}
