package ai

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Hooks (DA6, D8): commands that run at fixed moments of a run, in the
// conversation's workspace, as its owner (the person themself on their own
// computer):
//
//   - pre_tool: before a tool call; exit code 2 refuses the call and the
//     output tells the model why;
//   - post_tool: after a tool call (gofmt, prettier); the output goes to the
//     model with the result;
//   - user_message: when the user sends a message; the output is added to
//     what the model reads, exit code 2 stops the message;
//   - run_end: when a run finished (tests, a notification); the output is
//     shown in the conversation.
//
// They come from the workspace (.server-panel/hooks.json), which runs only
// after the user approved that exact content, and from the user's own list.
// 60 seconds each, 8 KB of output. Only someone who may manage the host runs
// hooks there (aitools checks).

const (
	HookPreTool     = "pre_tool"
	HookPostTool    = "post_tool"
	HookUserMessage = "user_message"
	HookRunEnd      = "run_end"

	HookTimeout     = 60 * time.Second
	HookOutputLimit = 8 << 10
	maxUserHooks    = 30
	hookBlockCode   = 2
)

var (
	ErrHookInvalid  = errorText("hook 写法不对：事件是 pre_tool、post_tool、user_message 或 run_end，命令一行，最多 2000 字符")
	ErrHookNotFound = errorText("hook not found")
	ErrHookLimit    = errorText("hook 太多了（每人最多 30 个）")
	hookToolPattern = regexp.MustCompile(`^[A-Za-z0-9_*?|]{0,200}$`)
)

var hookTables = []string{
	`CREATE TABLE IF NOT EXISTS ai_user_hooks (id TEXT PRIMARY KEY, user_id TEXT NOT NULL, event TEXT NOT NULL, tools TEXT NOT NULL, command TEXT NOT NULL, created_at TEXT NOT NULL)`,
	`CREATE INDEX IF NOT EXISTS ai_user_hooks_user ON ai_user_hooks (user_id)`,
	`CREATE TABLE IF NOT EXISTS ai_workspace_approvals (user_id TEXT NOT NULL, workspace_id TEXT NOT NULL, hash TEXT NOT NULL, approved_at TEXT NOT NULL, PRIMARY KEY (user_id, workspace_id))`,
}

func init() { extensionTables = append(extensionTables, hookTables...) }

// Hook is one hook. Tools narrows tool hooks: names or patterns separated by
// "|" (code_*|run_command); empty means every tool.
type Hook struct {
	ID        string `json:"id,omitempty"`
	Event     string `json:"event"`
	Tools     string `json:"tools,omitempty"`
	Command   string `json:"command"`
	Source    string `json:"source"`
	CreatedAt string `json:"createdAt,omitempty"`
}

// ValidHook checks a hook's event, tool pattern and command.
func ValidHook(hook Hook) (Hook, error) {
	hook.Event = strings.TrimSpace(hook.Event)
	hook.Tools = strings.TrimSpace(hook.Tools)
	hook.Command = strings.TrimSpace(hook.Command)
	switch hook.Event {
	case HookPreTool, HookPostTool, HookUserMessage, HookRunEnd:
	default:
		return Hook{}, ErrHookInvalid
	}
	if hook.Command == "" || len(hook.Command) > 2000 || strings.ContainsAny(hook.Command, "\r\n\x00") || !hookToolPattern.MatchString(hook.Tools) {
		return Hook{}, ErrHookInvalid
	}
	if hook.Event != HookPreTool && hook.Event != HookPostTool {
		hook.Tools = ""
	}
	return hook, nil
}

// coversTool says whether a tool hook applies to a tool.
func (h Hook) coversTool(tool string) bool {
	if h.Tools == "" {
		return true
	}
	for _, part := range strings.Split(h.Tools, "|") {
		if part = strings.TrimSpace(part); part != "" && globMatch(part, tool) {
			return true
		}
	}
	return false
}

// HookResult is what one hook did.
type HookResult struct {
	Hook     Hook   `json:"hook"`
	Output   string `json:"output"`
	ExitCode int    `json:"exitCode"`
	TimedOut bool   `json:"timedOut,omitempty"`
	Error    string `json:"error,omitempty"`
	Millis   int64  `json:"ms"`
}

// Blocked: the hook asked to stop what was about to happen.
func (r HookResult) Blocked() bool { return r.Error == "" && r.ExitCode == hookBlockCode }

// HookRunner runs one hook command in a workspace with env set (aitools).
type HookRunner func(ctx context.Context, userID, role string, ws Workspace, command string, env map[string]string) (HookResult, error)

// SetHookRunner wires the hook runner.
func (s *Service) SetHookRunner(runner HookRunner) {
	if s != nil {
		s.hookRunner = runner
	}
}

/* ---------- the user's hooks ---------- */

// UserHooks are the user's own hooks.
func (s *Service) UserHooks(ctx context.Context, userID string) ([]Hook, error) {
	if !s.extensions() {
		return nil, ErrUnavailable
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, event, tools, command, created_at FROM ai_user_hooks WHERE user_id=? ORDER BY created_at`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	hooks := []Hook{}
	for rows.Next() {
		hook := Hook{Source: RuleFromUser}
		if err := rows.Scan(&hook.ID, &hook.Event, &hook.Tools, &hook.Command, &hook.CreatedAt); err != nil {
			return nil, err
		}
		hooks = append(hooks, hook)
	}
	return hooks, rows.Err()
}

// AddUserHook keeps a hook of the user's own.
func (s *Service) AddUserHook(ctx context.Context, userID string, hook Hook) (Hook, error) {
	if !s.extensions() {
		return Hook{}, ErrUnavailable
	}
	hook, err := ValidHook(hook)
	if err != nil {
		return Hook{}, err
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_user_hooks WHERE user_id=?`, userID).Scan(&count); err != nil {
		return Hook{}, err
	}
	if count >= maxUserHooks {
		return Hook{}, ErrHookLimit
	}
	hook.ID, hook.Source, hook.CreatedAt = uuid.NewString(), RuleFromUser, formatTime(time.Now())
	_, err = s.db.ExecContext(ctx, `INSERT INTO ai_user_hooks (id, user_id, event, tools, command, created_at) VALUES (?,?,?,?,?,?)`, hook.ID, userID, hook.Event, hook.Tools, hook.Command, hook.CreatedAt)
	return hook, err
}

// DeleteUserHook removes one of the user's hooks.
func (s *Service) DeleteUserHook(ctx context.Context, userID, id string) error {
	if !s.extensions() {
		return ErrUnavailable
	}
	result, err := s.db.ExecContext(ctx, `DELETE FROM ai_user_hooks WHERE id=? AND user_id=?`, strings.TrimSpace(id), userID)
	if err != nil {
		return err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return ErrHookNotFound
	}
	return nil
}

/* ---------- approving a workspace's settings ---------- */

func (s *Service) workspaceConfigApproved(ctx context.Context, userID, workspaceID, hash string) bool {
	var stored string
	if err := s.db.QueryRowContext(ctx, `SELECT hash FROM ai_workspace_approvals WHERE user_id=? AND workspace_id=?`, userID, workspaceID).Scan(&stored); err != nil {
		return false
	}
	return stored == hash
}

// ErrWorkspaceConfigChanged: the files changed since the user looked at them.
var ErrWorkspaceConfigChanged = errorText("工作区的设置文件刚刚变了，请重新查看后再批准")

// ApproveWorkspaceConfig lets a workspace's hooks run and its allow rules
// count, for exactly the content the user saw (hash); empty hash revokes.
func (s *Service) ApproveWorkspaceConfig(ctx context.Context, userID, role, workspaceID, hash string) error {
	if !s.extensions() {
		return ErrUnavailable
	}
	if _, err := s.Workspace(ctx, userID, workspaceID); err != nil {
		return err
	}
	if strings.TrimSpace(hash) == "" {
		_, err := s.db.ExecContext(ctx, `DELETE FROM ai_workspace_approvals WHERE user_id=? AND workspace_id=?`, userID, workspaceID)
		return err
	}
	ForgetWorkspaceConfig(workspaceID)
	config, ok := s.workspaceConfig(ctx, userID, role, workspaceID)
	if !ok || config.Hash != hash {
		return ErrWorkspaceConfigChanged
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM ai_workspace_approvals WHERE user_id=? AND workspace_id=?`, userID, workspaceID); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO ai_workspace_approvals (user_id, workspace_id, hash, approved_at) VALUES (?,?,?,?)`, userID, workspaceID, hash, formatTime(time.Now()))
	return err
}

// WorkspacePermissions is a workspace's settings as the settings page shows them.
type WorkspacePermissions struct {
	Files    []string         `json:"files"`
	Rules    []PermissionRule `json:"rules"`
	Hooks    []Hook           `json:"hooks"`
	Hash     string           `json:"hash"`
	Approved bool             `json:"approved"`
	Errors   []string         `json:"errors,omitempty"`
}

// WorkspaceSettings reads a workspace's settings files for the settings page
// (fresh, not cached).
func (s *Service) WorkspaceSettings(ctx context.Context, userID, role, workspaceID string) (WorkspacePermissions, error) {
	if !s.extensions() {
		return WorkspacePermissions{}, ErrUnavailable
	}
	if _, err := s.Workspace(ctx, userID, workspaceID); err != nil {
		return WorkspacePermissions{}, err
	}
	ForgetWorkspaceConfig(workspaceID)
	config, ok := s.workspaceConfig(ctx, userID, role, workspaceID)
	if !ok {
		return WorkspacePermissions{Files: []string{}, Rules: []PermissionRule{}, Hooks: []Hook{}, Errors: []string{"读不到工作区的设置文件（主机或电脑不在线？）"}}, nil
	}
	out := WorkspacePermissions{Files: config.Files, Rules: config.listedRules(), Hooks: config.Hooks, Hash: config.Hash, Approved: config.Approved, Errors: config.Errors}
	if out.Files == nil {
		out.Files = []string{}
	}
	if out.Hooks == nil {
		out.Hooks = []Hook{}
	}
	return out, nil
}

/* ---------- running hooks ---------- */

// hookScope is where a run's hooks run: the user and the workspace.
type hookScope struct {
	userID, role, workspaceID string
	// toolsOnly: a sub-agent's run, which has no message or end of its own.
	toolsOnly bool
}

type hookScopeKey struct{}

func withHookScope(ctx context.Context, scope *hookScope) context.Context {
	return context.WithValue(ctx, hookScopeKey{}, scope)
}

func hookScopeFrom(ctx context.Context) *hookScope {
	scope, _ := ctx.Value(hookScopeKey{}).(*hookScope)
	return scope
}

// hooksFor are the hooks for an event (and tool) in the run's workspace: the
// approved workspace file's, then the user's.
func (s *Service) hooksFor(ctx context.Context, event, tool string) (*hookScope, Workspace, []Hook) {
	scope := hookScopeFrom(ctx)
	if scope == nil || scope.workspaceID == "" || s.hookRunner == nil || !s.extensions() {
		return nil, Workspace{}, nil
	}
	if scope.toolsOnly && (event == HookUserMessage || event == HookRunEnd) {
		return nil, Workspace{}, nil
	}
	ws, err := s.Workspace(ctx, scope.userID, scope.workspaceID)
	if err != nil {
		return nil, Workspace{}, nil
	}
	var candidates []Hook
	if config, ok := s.workspaceConfig(ctx, scope.userID, scope.role, scope.workspaceID); ok && config.Approved {
		candidates = append(candidates, config.Hooks...)
	}
	if own, err := s.UserHooks(ctx, scope.userID); err == nil {
		candidates = append(candidates, own...)
	}
	hooks := []Hook{}
	for _, hook := range candidates {
		if hook.Event == event && (tool == "" || hook.coversTool(tool)) {
			hooks = append(hooks, hook)
		}
	}
	return scope, ws, hooks
}

// runHooks runs the hooks for an event, one after another; a hook that
// blocks stops the rest.
func (s *Service) runHooks(ctx context.Context, event, tool string, env map[string]string) []HookResult {
	scope, ws, hooks := s.hooksFor(ctx, event, tool)
	if len(hooks) == 0 {
		return nil
	}
	results := []HookResult{}
	for _, hook := range hooks {
		full := map[string]string{"SP_HOOK_EVENT": event, "SP_WORKSPACE": ws.Root}
		if tool != "" {
			full["SP_TOOL_NAME"] = tool
		}
		for key, value := range env {
			full[key] = clipBytes(value, HookOutputLimit)
		}
		hookCtx, cancel := context.WithTimeout(ctx, HookTimeout+15*time.Second)
		started := time.Now()
		result, err := s.hookRunner(hookCtx, scope.userID, scope.role, ws, hook.Command, full)
		cancel()
		result.Hook = hook
		result.Millis = time.Since(started).Milliseconds()
		result.Output = clipBytes(strings.TrimSpace(result.Output), HookOutputLimit)
		if err != nil {
			result.Error = clipBytes(err.Error(), 400)
		}
		results = append(results, result)
		if result.Blocked() {
			break
		}
	}
	return results
}

// hookBlock is the first blocking result, if any.
func hookBlock(results []HookResult) (HookResult, bool) {
	for _, result := range results {
		if result.Blocked() {
			return result, true
		}
	}
	return HookResult{}, false
}

// hookReport is what the model reads about hooks that ran.
func hookReport(results []HookResult) []map[string]any {
	out := []map[string]any{}
	for _, result := range results {
		entry := map[string]any{"command": result.Hook.Command, "exitCode": result.ExitCode}
		if result.Output != "" {
			entry["output"] = result.Output
		}
		if result.Error != "" {
			entry["error"] = result.Error
		}
		if result.TimedOut {
			entry["timedOut"] = true
		}
		out = append(out, entry)
	}
	return out
}

// errHookBlocked carries a pre_tool hook's refusal to the model.
type errHookBlocked struct{ reason string }

func (e errHookBlocked) Error() string {
	if e.reason == "" {
		return "工作区的 hook 拒绝了这次调用"
	}
	return "工作区的 hook 拒绝了这次调用：" + e.reason
}

// ErrMessageBlocked: a user_message hook stopped the message.
type ErrMessageBlocked struct{ Reason string }

func (e ErrMessageBlocked) Error() string {
	if e.Reason == "" {
		return "工作区的 hook 拦下了这条消息"
	}
	return "工作区的 hook 拦下了这条消息：" + e.Reason
}

// IsMessageBlocked says whether err is a user_message hook's refusal.
func IsMessageBlocked(err error) bool {
	var blocked ErrMessageBlocked
	return errors.As(err, &blocked)
}

func clipBytes(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := text[:limit]
	for len(cut) > 0 && !utf8ValidTail(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut + "\n…（已截断）"
}

func utf8ValidTail(text string) bool { return strings.ToValidUTF8(text, "") == text }

// toolInputJSON is a tool's arguments for SP_TOOL_INPUT.
func toolInputJSON(arguments map[string]any) string {
	encoded, err := json.Marshal(arguments)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}
