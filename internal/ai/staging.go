package ai

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

// Review mode (DA7, D9): the assistant's file edits wait in a staging layer
// instead of being written to the workspace. The person accepts or rejects
// each file, or some of its blocks; only what is accepted is written, and
// the assistant is told what was rejected and why. One pending row per file:
// later edits of a staged file build on its staged content.

var stagingTables = []string{
	`CREATE TABLE IF NOT EXISTS ai_staged_changes (id TEXT PRIMARY KEY, user_id TEXT NOT NULL, workspace_id TEXT NOT NULL, conversation_id TEXT NOT NULL, run_id TEXT NOT NULL, path TEXT NOT NULL, kind TEXT NOT NULL, base_hash TEXT NOT NULL, base_content TEXT NOT NULL, new_content TEXT NOT NULL, status TEXT NOT NULL, accepted TEXT NOT NULL, reason TEXT NOT NULL, notified INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL, updated_at TEXT NOT NULL)`,
	`CREATE INDEX IF NOT EXISTS ai_staged_changes_ws ON ai_staged_changes (user_id, workspace_id, status)`,
	`CREATE INDEX IF NOT EXISTS ai_staged_changes_conv ON ai_staged_changes (conversation_id, status)`,
}

func init() { extensionTables = append(extensionTables, stagingTables...) }

const (
	StagedPending  = "pending"
	StagedAccepted = "accepted"
	StagedPartial  = "partial"
	StagedRejected = "rejected"

	maxPendingStaged = 200
)

var (
	ErrStagedNotFound = errorText("staged change not found")
	ErrStagedLimit    = errorText("待审改动太多了（最多 200 个文件），先审阅一些")
	ErrStagedResolved = errorText("这个改动已经审阅过了")
)

// StagedChange is one file's edit waiting for review.
type StagedChange struct {
	ID             string `json:"id"`
	WorkspaceID    string `json:"workspaceId"`
	ConversationID string `json:"conversationId"`
	RunID          string `json:"runId"`
	Path           string `json:"path"`
	// Kind is edit or create.
	Kind string `json:"kind"`
	// BaseHash is the file's digest when it was first staged; it must still
	// be there when the change is accepted.
	BaseHash    string `json:"baseHash"`
	BaseContent string `json:"-"`
	NewContent  string `json:"-"`
	Status      string `json:"status"`
	// Accepted says what was taken: "all", "none" or "2/3" blocks.
	Accepted  string `json:"accepted,omitempty"`
	Reason    string `json:"reason,omitempty"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

const stagedColumns = `id, workspace_id, conversation_id, run_id, path, kind, base_hash, base_content, new_content, status, accepted, reason, created_at, updated_at`

func scanStaged(row interface{ Scan(...any) error }) (StagedChange, error) {
	var item StagedChange
	err := row.Scan(&item.ID, &item.WorkspaceID, &item.ConversationID, &item.RunID, &item.Path, &item.Kind, &item.BaseHash, &item.BaseContent, &item.NewContent, &item.Status, &item.Accepted, &item.Reason, &item.CreatedAt, &item.UpdatedAt)
	return item, err
}

/* ---------- the run's review mode ---------- */

type reviewKey struct{}

type reviewScope struct{ conversationID string }

// WithReviewEdits turns review mode on for a run's file edits.
func WithReviewEdits(ctx context.Context, conversationID string) context.Context {
	return context.WithValue(ctx, reviewKey{}, reviewScope{conversationID: conversationID})
}

// ReviewEdits says whether the run's file edits are staged, and for which
// conversation.
func ReviewEdits(ctx context.Context) (string, bool) {
	scope, ok := ctx.Value(reviewKey{}).(reviewScope)
	return scope.conversationID, ok
}

/* ---------- store ---------- */

// PendingStaged is the file's edit waiting for review, if there is one.
func (s *Service) PendingStaged(ctx context.Context, userID, workspaceID, path string) (StagedChange, bool) {
	if !s.extensions() {
		return StagedChange{}, false
	}
	item, err := scanStaged(s.db.QueryRowContext(ctx, `SELECT `+stagedColumns+` FROM ai_staged_changes WHERE user_id=? AND workspace_id=? AND path=? AND status=?`, userID, workspaceID, path, StagedPending))
	return item, err == nil
}

// StageChange keeps an edit for review: a new pending row, or the file's
// pending row with its new content. An edit that brings the file back to
// what is on disk drops the row (dropped=true).
func (s *Service) StageChange(ctx context.Context, userID string, change StagedChange) (StagedChange, bool, error) {
	if !s.extensions() {
		return StagedChange{}, false, ErrUnavailable
	}
	now := formatTime(time.Now())
	if existing, ok := s.PendingStaged(ctx, userID, change.WorkspaceID, change.Path); ok {
		if change.NewContent == existing.BaseContent && existing.Kind != "create" {
			_, err := s.db.ExecContext(ctx, `DELETE FROM ai_staged_changes WHERE id=? AND user_id=?`, existing.ID, userID)
			return existing, true, err
		}
		existing.NewContent, existing.RunID, existing.UpdatedAt = change.NewContent, change.RunID, now
		if change.ConversationID != "" {
			existing.ConversationID = change.ConversationID
		}
		_, err := s.db.ExecContext(ctx, `UPDATE ai_staged_changes SET new_content=?, run_id=?, conversation_id=?, updated_at=? WHERE id=? AND user_id=?`, existing.NewContent, existing.RunID, existing.ConversationID, now, existing.ID, userID)
		return existing, false, err
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_staged_changes WHERE user_id=? AND status=?`, userID, StagedPending).Scan(&count); err != nil {
		return StagedChange{}, false, err
	}
	if count >= maxPendingStaged {
		return StagedChange{}, false, ErrStagedLimit
	}
	buffer := make([]byte, 8)
	_, _ = rand.Read(buffer)
	change.ID = "stg_" + hex.EncodeToString(buffer)
	change.Status, change.Accepted, change.Reason = StagedPending, "", ""
	change.CreatedAt, change.UpdatedAt = now, now
	_, err := s.db.ExecContext(ctx, `INSERT INTO ai_staged_changes (id, user_id, workspace_id, conversation_id, run_id, path, kind, base_hash, base_content, new_content, status, accepted, reason, notified, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,0,?,?)`,
		change.ID, userID, change.WorkspaceID, change.ConversationID, change.RunID, change.Path, change.Kind, change.BaseHash, change.BaseContent, change.NewContent, change.Status, "", "", now, now)
	return change, false, err
}

// StagedChanges lists a workspace's staged edits (status "" = pending),
// oldest first.
func (s *Service) StagedChanges(ctx context.Context, userID, workspaceID, status string) ([]StagedChange, error) {
	if !s.extensions() {
		return nil, ErrUnavailable
	}
	if status == "" {
		status = StagedPending
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+stagedColumns+` FROM ai_staged_changes WHERE user_id=? AND workspace_id=? AND status=? ORDER BY created_at LIMIT 500`, userID, workspaceID, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StagedChange{}
	for rows.Next() {
		item, err := scanStaged(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// StagedChangeByID is one of the user's staged edits.
func (s *Service) StagedChangeByID(ctx context.Context, userID, workspaceID, id string) (StagedChange, error) {
	if !s.extensions() {
		return StagedChange{}, ErrUnavailable
	}
	item, err := scanStaged(s.db.QueryRowContext(ctx, `SELECT `+stagedColumns+` FROM ai_staged_changes WHERE id=? AND user_id=? AND workspace_id=?`, strings.TrimSpace(id), userID, workspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return StagedChange{}, ErrStagedNotFound
	}
	return item, err
}

// ResolveStaged records the person's decision on a pending edit.
func (s *Service) ResolveStaged(ctx context.Context, userID, id, status, accepted, reason string) error {
	if !s.extensions() {
		return ErrUnavailable
	}
	result, err := s.db.ExecContext(ctx, `UPDATE ai_staged_changes SET status=?, accepted=?, reason=?, updated_at=? WHERE id=? AND user_id=? AND status=?`, status, accepted, clipRunes(strings.TrimSpace(reason), 500), formatTime(time.Now()), id, userID, StagedPending)
	if err != nil {
		return err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return ErrStagedResolved
	}
	return nil
}

// discardStagedSince rejects a conversation's pending edits staged since a
// moment (rewinding to a message); the assistant is not told about them.
func (s *Service) discardStagedSince(ctx context.Context, userID, conversationID, since string) (int, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE ai_staged_changes SET status=?, accepted='none', reason=?, notified=1, updated_at=? WHERE user_id=? AND conversation_id=? AND status=? AND created_at>=?`, StagedRejected, "回退到之前的消息", formatTime(time.Now()), userID, conversationID, StagedPending, since)
	if err != nil {
		return 0, err
	}
	count, _ := result.RowsAffected()
	return int(count), nil
}

// reviewSection tells the model about review mode, the edits still waiting,
// and the decisions it has not heard of yet (marked as told).
func (s *Service) reviewSection(ctx context.Context, userID, conversationID string, reviewing bool) string {
	var out strings.Builder
	if reviewing {
		out.WriteString("\n\n## 审阅模式\n用 code_edit、code_multi_edit、code_write 做的文件改动先放进待审区，用户审阅后才写入工作区；同一个文件之后按待审版本读和改。删除和移动文件会请用户确认。不要说改动已经生效，说明它们在等用户审阅。")
	}
	if !s.extensions() || conversationID == "" {
		return out.String()
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, path, status, accepted, reason FROM ai_staged_changes WHERE user_id=? AND conversation_id=? AND (status=? OR notified=0) ORDER BY updated_at LIMIT 60`, userID, conversationID, StagedPending)
	if err != nil {
		return out.String()
	}
	var pending, decided []string
	var told []string
	for rows.Next() {
		var id, path, status, accepted, reason string
		if rows.Scan(&id, &path, &status, &accepted, &reason) != nil {
			continue
		}
		switch status {
		case StagedPending:
			pending = append(pending, path)
		case StagedAccepted:
			decided = append(decided, "- 接受了 "+path)
			told = append(told, id)
		case StagedPartial:
			line := "- 部分接受 " + path + "（接受的块：" + accepted + "）"
			if reason != "" {
				line += "，原因：" + reason
			}
			decided = append(decided, line)
			told = append(told, id)
		case StagedRejected:
			line := "- 拒绝了 " + path
			if reason != "" {
				line += "，原因：" + reason
			}
			decided = append(decided, line)
			told = append(told, id)
		}
	}
	_ = rows.Close()
	if len(decided) > 0 {
		out.WriteString("\n\n## 用户审阅了你的待审改动\n" + strings.Join(decided, "\n") + "\n被拒绝的部分没有写入；需要时换个做法，不要原样再提。")
	}
	if len(pending) > 0 {
		out.WriteString("\n\n## 还在等用户审阅的文件\n" + strings.Join(pending, "\n"))
	}
	for _, id := range told {
		_, _ = s.db.ExecContext(context.WithoutCancel(ctx), `UPDATE ai_staged_changes SET notified=1 WHERE id=? AND user_id=?`, id, userID)
	}
	return out.String()
}
