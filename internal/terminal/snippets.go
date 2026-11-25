package terminal

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Terminal snippet library & dangerous-command guard: stores reusable ops
// snippets in the panel DB (with built-in defaults) and flags destructive
// shell commands before execution.

type Snippet struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Category    string    `json:"category"`
	Command     string    `json:"command"`
	Description string    `json:"description,omitempty"`
	Builtin     bool      `json:"builtin,omitempty"`
	CreatedBy   string    `json:"createdBy,omitempty"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

type CommandGuardResult struct {
	Dangerous bool   `json:"dangerous"`
	ReasonZh  string `json:"reasonZh,omitempty"`
	ReasonEn  string `json:"reasonEn,omitempty"`
}

var dangerousTerminalPatterns = []struct {
	re *regexp.Regexp
	zh string
	en string
}{
	{regexp.MustCompile(`(?i)\brm\s+(-[a-zA-Z]*r[a-zA-Z]*f|-[a-zA-Z]*f[a-zA-Z]*r)\s+(/\s*$|/\*|--no-preserve-root)`), "检测到高危根目录递归删除命令（rm -rf /）。", "Destructive root recursive delete (rm -rf /) detected."},
	{regexp.MustCompile(`(?i)\bmkfs(\.[a-z0-9]+)?\b`), "检测到磁盘格式化命令（mkfs），将清空整块分区数据。", "Filesystem format command (mkfs) detected."},
	{regexp.MustCompile(`(?i)\bdd\b[^;\n]*\bof=/dev/(sd|vd|nvme|xvd|hd)`), "检测到直接覆写块设备的 dd 命令，可能导致系统无法启动。", "Raw block-device overwrite via dd detected."},
	{regexp.MustCompile(`:\(\)\s*\{\s*:\s*\|\s*:\s*&\s*\}\s*;\s*:`), "检测到 Fork 炸弹命令。", "Fork bomb pattern detected."},
}

// InspectTerminalCommand checks whether a command matches high-risk destructive patterns.
func InspectTerminalCommand(cmd string) CommandGuardResult {
	for _, p := range dangerousTerminalPatterns {
		if p.re.MatchString(cmd) {
			return CommandGuardResult{Dangerous: true, ReasonZh: p.zh, ReasonEn: p.en}
		}
	}
	return CommandGuardResult{Dangerous: false}
}

func builtinSnippets() []Snippet {
	return []Snippet{
		{ID: "builtin-top-mem", Title: "内存占用 Top 15 进程", Category: "diagnose", Command: "ps aux --sort=-%mem | head -n 16", Builtin: true},
		{ID: "builtin-ports", Title: "查看全部监听端口与进程", Category: "network", Command: "ss -tulpn", Builtin: true},
		{ID: "builtin-disk", Title: "根目录磁盘占用 Top 20", Category: "storage", Command: "du -h -x --max-depth=1 / 2>/dev/null | sort -hr | head -n 20", Builtin: true},
		{ID: "builtin-failed-svc", Title: "查看异常 systemd 服务", Category: "service", Command: "systemctl --failed", Builtin: true},
		{ID: "builtin-docker-stats", Title: "Docker 容器资源快照", Category: "docker", Command: "docker stats --no-stream", Builtin: true},
	}
}

var (
	snippetMu    sync.Mutex
	snippetDB    *sql.DB
	snippetReady bool
)

func SetSnippetDB(db *sql.DB) {
	snippetMu.Lock()
	defer snippetMu.Unlock()
	snippetDB = db
	snippetReady = false
}

func ensureSnippetTable(ctx context.Context) *sql.DB {
	snippetMu.Lock()
	defer snippetMu.Unlock()
	if snippetDB == nil {
		return nil
	}
	if !snippetReady {
		_, _ = snippetDB.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS terminal_snippets (
			id TEXT PRIMARY KEY,
			title TEXT NOT NULL,
			category TEXT NOT NULL DEFAULT 'general',
			command TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			created_by TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL
		)`)
		snippetReady = true
	}
	return snippetDB
}

// ErrSnippetNotFound is a snippet that does not exist or belongs to
// another account.
var ErrSnippetNotFound = errors.New("snippet not found")

// ListSnippets returns the built-in snippets and the ones userID saved.
// Snippets are personal: another account's commands may name its paths,
// hosts or tokens, and an account must not edit what someone else runs.
func ListSnippets(ctx context.Context, userID string) []Snippet {
	out := builtinSnippets()
	db := ensureSnippetTable(ctx)
	if db == nil {
		return out
	}
	rows, err := db.QueryContext(ctx, `SELECT id, title, category, command, description, created_by, updated_at FROM terminal_snippets WHERE created_by = ? ORDER BY updated_at DESC LIMIT 100`, userID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var s Snippet
		var at string
		if rows.Scan(&s.ID, &s.Title, &s.Category, &s.Command, &s.Description, &s.CreatedBy, &at) == nil {
			s.UpdatedAt, _ = time.Parse(time.RFC3339Nano, at)
			out = append(out, s)
		}
	}
	return out
}

// SaveSnippet adds a snippet for userID, or changes one of theirs when
// in.ID names it. An id that belongs to another account is refused.
func SaveSnippet(ctx context.Context, userID string, in Snippet) (Snippet, error) {
	in.Title = strings.TrimSpace(in.Title)
	in.Command = strings.TrimSpace(in.Command)
	if in.Title == "" || in.Command == "" {
		return Snippet{}, errors.New("title and command are required")
	}
	if strings.TrimSpace(in.Category) == "" {
		in.Category = "general"
	}
	if strings.TrimSpace(in.ID) == "" || strings.HasPrefix(in.ID, "builtin-") {
		in.ID = uuid.NewString()
	}
	in.CreatedBy = userID
	in.UpdatedAt = time.Now().UTC()
	db := ensureSnippetTable(ctx)
	if db == nil {
		return in, nil
	}
	result, err := db.ExecContext(ctx,
		`INSERT INTO terminal_snippets (id, title, category, command, description, created_by, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (id) DO UPDATE SET title=excluded.title, category=excluded.category, command=excluded.command, description=excluded.description, updated_at=excluded.updated_at
		 WHERE terminal_snippets.created_by = excluded.created_by`,
		in.ID, in.Title, in.Category, in.Command, in.Description, in.CreatedBy, in.UpdatedAt.Format(time.RFC3339Nano),
	)
	if err != nil {
		return Snippet{}, err
	}
	if changed, err := result.RowsAffected(); err == nil && changed == 0 {
		return Snippet{}, ErrSnippetNotFound
	}
	return in, nil
}

// DeleteSnippet removes one of userID's snippets.
func DeleteSnippet(ctx context.Context, userID, id string) error {
	id = strings.TrimSpace(id)
	if id == "" || strings.HasPrefix(id, "builtin-") {
		return errors.New("cannot delete built-in snippet")
	}
	db := ensureSnippetTable(ctx)
	if db == nil {
		return nil
	}
	result, err := db.ExecContext(ctx, `DELETE FROM terminal_snippets WHERE id = ? AND created_by = ?`, id, userID)
	if err != nil {
		return err
	}
	if changed, err := result.RowsAffected(); err == nil && changed == 0 {
		return ErrSnippetNotFound
	}
	return nil
}
