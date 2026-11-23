package ai

// Changes (plan A6). Every tool that changes something declares how it
// checks its own work (Verify, or NoVerify with the reason it cannot) and how
// the change is undone (Undo, or NoUndo with the reason it cannot). applyChange
// runs such a tool, checks it, records it in ai_changes and returns what the
// card and the model need: whether the check passed and whether and how the
// change can be undone. An undo runs on the server from the stored record;
// the browser only names the change, never the arguments.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/dapenginfo/server-panel-v4/internal/recovery"
)

// RecoveryRestoreTool undoes a delete from the recycle bin (log-audit design
// LA7): a delete keeps a recovery point, and its change record points there.
const RecoveryRestoreTool = "recovery_restore"

// Verification is what a change tool found when it checked its own work.
type Verification struct {
	OK     bool
	Detail string
}

// UndoPlan reverses one change. Tool names another tool run with Arguments
// (through its Prepare, as a confirmation card would); an empty Tool means
// the changing tool's own Revert. Reason, when set, says why this call
// cannot be undone.
type UndoPlan struct {
	Tool      string         `json:"tool,omitempty"`
	Arguments map[string]any `json:"arguments,omitempty"`
	Summary   string         `json:"summary,omitempty"`
	Reason    string         `json:"reason,omitempty"`
}

// Change states.
const (
	ChangeDone       = "done"
	ChangeUndoing    = "undoing"
	ChangeUndone     = "undone"
	ChangeUndoFailed = "undo_failed"
)

var (
	ErrChangeNotFound     = errorText("AI change not found")
	ErrChangeUndone       = errorText("AI change was already undone")
	ErrChangeNotUndoable  = errorText("AI change cannot be undone")
	errChangeToolMissing  = errorText("the tool that undoes this change is no longer available to this account")
	errReadOnlyUndo       = errorText("read-only accounts cannot make changes")
	changeVerifyTimeout   = 90 * time.Second
	changeRetention       = 90 * 24 * time.Hour
	changeHistoryMaxLimit = 200
)

var changeTables = []string{
	`CREATE TABLE IF NOT EXISTS ai_changes (id TEXT PRIMARY KEY, user_id TEXT NOT NULL, host_id TEXT NOT NULL, tool TEXT NOT NULL, summary TEXT NOT NULL, risk TEXT NOT NULL, source TEXT NOT NULL, verified TEXT NOT NULL, verify_detail TEXT NOT NULL, undo TEXT NOT NULL, undo_reason TEXT NOT NULL, status TEXT NOT NULL, detail TEXT NOT NULL, created_at TEXT NOT NULL, undone_at TEXT NOT NULL)`,
	`CREATE INDEX IF NOT EXISTS ai_changes_user ON ai_changes (user_id, created_at)`,
}

func init() { extensionTables = append(extensionTables, changeTables...) }

// ChangeRecord is one change an AI tool made.
type ChangeRecord struct {
	ID            string    `json:"id"`
	HostID        string    `json:"hostId,omitempty"`
	Tool          string    `json:"tool"`
	Summary       string    `json:"summary"`
	Risk          string    `json:"risk"`
	Source        string    `json:"source"`
	Verified      string    `json:"verified"`
	VerifyDetail  string    `json:"verifyDetail,omitempty"`
	UndoAvailable bool      `json:"undoAvailable"`
	UndoSummary   string    `json:"undoSummary,omitempty"`
	UndoReason    string    `json:"undoReason,omitempty"`
	Status        string    `json:"status"`
	Detail        string    `json:"detail,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
	UndoneAt      time.Time `json:"undoneAt,omitzero"`
}

// applyChange runs a change tool and checks it. meta is nil for a read-only
// tool or a failed run.
func (s *Service) applyChange(ctx context.Context, tool LocalTool, call LocalCall, summary, risk, source string) (any, error, map[string]any) {
	// Deletes made by the assistant keep recovery points like the panel's
	// own; the points kept during this call become its undo.
	ctx = recovery.WithSource(ctx, "ai")
	ctx, kept := recovery.WithCollector(ctx)
	value, err := tool.Run(ctx, call)
	if err != nil || tool.ReadOnly || tool.Name == planToolName {
		return value, err, nil
	}
	return value, nil, s.checkChange(ctx, tool, call, summary, risk, source, value, kept.IDs)
}

func (s *Service) checkChange(ctx context.Context, tool LocalTool, call LocalCall, summary, risk, source string, value any, points []string) map[string]any {
	meta := map[string]any{}
	verified := ""
	detail := ""
	switch {
	case tool.Verify != nil:
		verifyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), changeVerifyTimeout)
		check := tool.Verify(verifyCtx, call, value)
		cancel()
		meta["verified"] = check.OK
		verified, detail = "failed", check.Detail
		if check.OK {
			verified = "ok"
		}
	case tool.NoVerify != "":
		verified, detail = "none", tool.NoVerify
	}
	if detail != "" {
		meta["verification"] = detail
	}
	plan := UndoPlan{Reason: tool.NoUndo}
	if tool.Undo != nil {
		plan = tool.Undo(call, value)
	}
	if len(points) > 0 {
		meta["recoveryPoints"] = points
		if plan.Tool == "" && tool.Revert == nil && tool.Name != RecoveryRestoreTool {
			plan = UndoPlan{Tool: RecoveryRestoreTool, Arguments: map[string]any{"pointIds": points}, Summary: "从回收站恢复删除的内容 / Restore what was deleted from the recycle bin"}
		}
	}
	if plan.Reason == "" && plan.Tool == "" && tool.Revert == nil {
		plan.Reason = "这个工具没有撤销方式"
	}
	hostID := firstNonEmpty(stringArgument(call.Arguments, "hostId"), call.HostID)
	if risk == "" {
		risk = firstNonEmpty(tool.Risk, "L2")
	}
	if summary == "" && tool.Summary != nil {
		summary = tool.Summary(call.Arguments)
	}
	record := ChangeRecord{ID: uuid.NewString(), HostID: hostID, Tool: tool.Name, Summary: firstNonEmpty(summary, tool.Name), Risk: risk, Source: source, Verified: verified, VerifyDetail: detail, UndoAvailable: plan.Reason == "", UndoSummary: plan.Summary, UndoReason: plan.Reason, Status: ChangeDone, CreatedAt: s.cfg.Now().UTC()}
	if s.extensions() {
		undo := ""
		if record.UndoAvailable {
			data, _ := json.Marshal(plan)
			undo = string(data)
		}
		storeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		_, err := s.db.ExecContext(storeCtx, `INSERT INTO ai_changes (id, user_id, host_id, tool, summary, risk, source, verified, verify_detail, undo, undo_reason, status, detail, created_at, undone_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?, '')`,
			record.ID, call.UserID, record.HostID, record.Tool, truncate(record.Summary, 4000), record.Risk, record.Source, record.Verified, truncate(record.VerifyDetail, 1000), undo, record.UndoReason, record.Status, record.CreatedAt.Format(time.RFC3339Nano))
		cancel()
		if err == nil {
			meta["changeId"] = record.ID
		} else if record.UndoAvailable {
			record.UndoAvailable, record.UndoReason = false, "这次修改没能记录下来，无法从这里撤销"
		}
	} else if record.UndoAvailable {
		record.UndoAvailable, record.UndoReason = false, "变更记录尚未就绪，无法从这里撤销"
	}
	if record.UndoAvailable {
		meta["undo"] = map[string]any{"available": true, "summary": record.UndoSummary}
	} else {
		meta["undo"] = map[string]any{"available": false, "reason": record.UndoReason}
	}
	if verified == "failed" {
		if record.UndoAvailable {
			meta["hint"] = "改动后的检查没有通过。把检查结果告诉用户，并说明可以在卡片上一键撤销；不要自行再做修改去掩盖。"
		} else {
			meta["hint"] = "改动后的检查没有通过，而且这次修改不能自动撤销。把检查结果如实告诉用户，等用户决定下一步。"
		}
	}
	return meta
}

// withChange adds the change facts to a tool result the model and card read.
func withChange(value any, meta map[string]any) any {
	if len(meta) == 0 {
		return value
	}
	out := map[string]any{}
	if object, ok := value.(map[string]any); ok {
		for key, item := range object {
			out[key] = item
		}
	} else {
		out["result"] = value
	}
	for key, item := range meta {
		out[key] = item
	}
	return out
}

func scanChange(scanner interface{ Scan(...any) error }) (ChangeRecord, UndoPlan, string, error) {
	var record ChangeRecord
	var userID, undo, created, undone string
	if err := scanner.Scan(&record.ID, &userID, &record.HostID, &record.Tool, &record.Summary, &record.Risk, &record.Source, &record.Verified, &record.VerifyDetail, &undo, &record.UndoReason, &record.Status, &record.Detail, &created, &undone); err != nil {
		return ChangeRecord{}, UndoPlan{}, "", err
	}
	record.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	if undone != "" {
		record.UndoneAt, _ = time.Parse(time.RFC3339Nano, undone)
	}
	var plan UndoPlan
	if undo != "" && json.Unmarshal([]byte(undo), &plan) == nil {
		record.UndoAvailable = record.Status == ChangeDone || record.Status == ChangeUndoFailed
		record.UndoSummary = plan.Summary
	}
	return record, plan, userID, nil
}

const changeColumns = `id, user_id, host_id, tool, summary, risk, source, verified, verify_detail, undo, undo_reason, status, detail, created_at, undone_at`

// Changes lists the user's recent AI changes, newest first.
func (s *Service) Changes(ctx context.Context, userID, hostID string, limit int) ([]ChangeRecord, error) {
	if !s.extensions() {
		return []ChangeRecord{}, nil
	}
	if limit <= 0 || limit > changeHistoryMaxLimit {
		limit = 50
	}
	_, _ = s.db.ExecContext(ctx, `DELETE FROM ai_changes WHERE created_at < ?`, s.cfg.Now().Add(-changeRetention).UTC().Format(time.RFC3339Nano))
	query := `SELECT ` + changeColumns + ` FROM ai_changes WHERE user_id=?`
	args := []any{userID}
	if strings.TrimSpace(hostID) != "" {
		query += ` AND host_id=?`
		args = append(args, hostID)
	}
	rows, err := s.db.QueryContext(ctx, query+` ORDER BY created_at DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ChangeRecord{}
	for rows.Next() {
		record, _, _, err := scanChange(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, record)
	}
	return out, rows.Err()
}

// Change reads one of the user's changes.
func (s *Service) Change(ctx context.Context, userID, id string) (ChangeRecord, error) {
	record, _, err := s.loadChange(ctx, userID, id)
	return record, err
}

func (s *Service) loadChange(ctx context.Context, userID, id string) (ChangeRecord, UndoPlan, error) {
	if !s.extensions() || strings.TrimSpace(id) == "" {
		return ChangeRecord{}, UndoPlan{}, ErrChangeNotFound
	}
	record, plan, owner, err := scanChange(s.db.QueryRowContext(ctx, `SELECT `+changeColumns+` FROM ai_changes WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) || (err == nil && owner != userID) {
		return ChangeRecord{}, UndoPlan{}, ErrChangeNotFound
	}
	return record, plan, err
}

// FindUndoableConfigRestore locates a server-recorded undoable config_restore
// change owned by userID on hostID matching the requested path and mode.
func (s *Service) FindUndoableConfigRestore(ctx context.Context, userID, hostID, targetPath, backup string, remove bool) (string, error) {
	if !s.extensions() || strings.TrimSpace(userID) == "" || strings.TrimSpace(hostID) == "" || strings.TrimSpace(targetPath) == "" {
		return "", ErrChangeNotFound
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+changeColumns+` FROM ai_changes WHERE user_id=? AND host_id=? AND status IN (?, ?) ORDER BY created_at DESC LIMIT 200`, userID, hostID, ChangeDone, ChangeUndoFailed)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	wantPath := strings.TrimSpace(targetPath)
	wantBackup := strings.TrimSpace(backup)
	for rows.Next() {
		record, plan, _, scanErr := scanChange(rows)
		if scanErr != nil || !record.UndoAvailable || plan.Tool != "config_restore" {
			continue
		}
		recPath, _ := plan.Arguments["path"].(string)
		if strings.TrimSpace(recPath) != wantPath {
			continue
		}
		recRemove, _ := plan.Arguments["remove"].(bool)
		if recRemove != remove {
			continue
		}
		if !remove && wantBackup != "" {
			recBackup, _ := plan.Arguments["backup"].(string)
			if strings.TrimSpace(recBackup) != wantBackup {
				continue
			}
		}
		return record.ID, nil
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	return "", ErrChangeNotFound
}

// UndoChangeByID reverses one recorded change. The click is the
// confirmation; the stored plan runs on the change's own host after host
// access and the account's role are checked again.
func (s *Service) UndoChangeByID(ctx context.Context, userID, role, id string) (ChangeRecord, any, error) {
	if s == nil {
		return ChangeRecord{}, nil, ErrUnavailable
	}
	record, plan, err := s.loadChange(ctx, userID, id)
	if err != nil {
		return ChangeRecord{}, nil, err
	}
	if record.Status == ChangeUndone || record.Status == ChangeUndoing {
		return record, nil, ErrChangeUndone
	}
	if !record.UndoAvailable {
		return record, nil, ErrChangeNotUndoable
	}
	if strings.EqualFold(role, "readonly") {
		return record, nil, errReadOnlyUndo
	}
	var original, target *LocalTool
	tools := s.toolset(ctx, userID, role, record.HostID, "")
	for index := range tools {
		if tools[index].Name == record.Tool {
			original = &tools[index]
		}
		if plan.Tool != "" && tools[index].Name == plan.Tool {
			target = &tools[index]
		}
	}
	if (plan.Tool == "" && (original == nil || original.Revert == nil)) || (plan.Tool != "" && target == nil) {
		return record, nil, errChangeToolMissing
	}
	arguments := map[string]any{}
	for key, value := range plan.Arguments {
		arguments[key] = value
	}
	if err := s.CheckHostAccess(ctx, toolHosts(arguments, record.HostID, true), true); err != nil {
		return record, nil, err
	}
	claimed, err := s.db.ExecContext(ctx, `UPDATE ai_changes SET status=? WHERE id=? AND user_id=? AND status IN (?, ?)`, ChangeUndoing, record.ID, userID, ChangeDone, ChangeUndoFailed)
	if err != nil {
		return record, nil, err
	}
	if n, _ := claimed.RowsAffected(); n == 0 {
		return record, nil, ErrChangeUndone
	}
	call := LocalCall{UserID: userID, Role: role, HostID: record.HostID, Arguments: arguments}
	var value any
	var runErr error
	verified := ""
	if target != nil {
		if target.Prepare != nil {
			_, prepared, prepareErr := target.Prepare(ctx, call)
			if prepareErr != nil {
				runErr = prepareErr
			} else if prepared != nil {
				call.Arguments = prepared
			}
		}
		if runErr == nil {
			value, runErr = target.Run(ctx, call)
		}
		if runErr == nil && target.Verify != nil {
			verifyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), changeVerifyTimeout)
			check := target.Verify(verifyCtx, call, value)
			cancel()
			verified = "failed"
			if check.OK {
				verified = "ok"
			}
		}
	} else {
		value, runErr = original.Revert(ctx, call)
	}
	status, detail := ChangeUndone, ""
	if runErr != nil {
		status, detail = ChangeUndoFailed, truncate(redact(runErr.Error(), ""), 500)
	} else if verified == "failed" {
		detail = "撤销已执行，但撤销后的检查没有通过"
	}
	storeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	now := s.cfg.Now().UTC()
	_, _ = s.db.ExecContext(storeCtx, `UPDATE ai_changes SET status=?, detail=?, undone_at=? WHERE id=?`, status, detail, now.Format(time.RFC3339Nano), record.ID)
	record.Status, record.Detail = status, detail
	if status == ChangeUndone {
		record.UndoneAt, record.UndoAvailable = now, false
	}
	return record, value, runErr
}

// undoPreview says on the confirmation card, before anything runs, whether
// the change can be undone afterwards. Undo functions are asked with no
// result: they name the reason when the arguments alone rule an undo out,
// and return an empty plan when the result will decide.
func undoPreview(tool LocalTool, call LocalCall) map[string]any {
	if tool.ReadOnly {
		return nil
	}
	reason := tool.NoUndo
	if reason == "" && tool.Undo != nil {
		reason = tool.Undo(call, nil).Reason
	} else if reason == "" && tool.Revert == nil {
		reason = "这个工具没有撤销方式"
	}
	if reason != "" {
		return map[string]any{"available": false, "reason": reason}
	}
	return map[string]any{"available": true}
}
