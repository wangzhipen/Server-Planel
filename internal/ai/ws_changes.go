package ai

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"time"
)

// Workspace changes (AG4): one row per file the assistant changed, with the
// lines added and removed and where the file's earlier content was kept, so
// the right-hand panel can list them and any of them can be put back.

var wsChangeTables = []string{
	`CREATE TABLE IF NOT EXISTS ai_ws_changes (id TEXT PRIMARY KEY, user_id TEXT NOT NULL, workspace_id TEXT NOT NULL, run_id TEXT NOT NULL, path TEXT NOT NULL, kind TEXT NOT NULL, to_path TEXT NOT NULL, before_hash TEXT NOT NULL, after_hash TEXT NOT NULL, added INTEGER NOT NULL, removed INTEGER NOT NULL, snapshot TEXT NOT NULL, reverted INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL)`,
	`CREATE INDEX IF NOT EXISTS ai_ws_changes_ws ON ai_ws_changes (workspace_id, created_at)`,
	`CREATE INDEX IF NOT EXISTS ai_ws_changes_run ON ai_ws_changes (run_id)`,
}

func init() { extensionTables = append(extensionTables, wsChangeTables...) }

// WorkspaceChange is one change to one file.
type WorkspaceChange struct {
	ID          string `json:"id"`
	UserID      string `json:"-"`
	WorkspaceID string `json:"workspaceId"`
	RunID       string `json:"runId"`
	Path        string `json:"path"`
	// Kind is edit, create, delete or move (ToPath is the new place).
	Kind       string `json:"kind"`
	ToPath     string `json:"toPath,omitempty"`
	BeforeHash string `json:"beforeHash"`
	AfterHash  string `json:"afterHash"`
	Added      int    `json:"added"`
	Removed    int    `json:"removed"`
	// Snapshot is where the file was before the run first changed it
	// (relative to the workspace root), "" when it did not exist.
	Snapshot  string `json:"snapshot"`
	Reverted  bool   `json:"reverted"`
	CreatedAt string `json:"createdAt"`
}

const wsChangeColumns = `id, user_id, workspace_id, run_id, path, kind, to_path, before_hash, after_hash, added, removed, snapshot, reverted, created_at`

func scanWorkspaceChange(row interface{ Scan(...any) error }) (WorkspaceChange, error) {
	var item WorkspaceChange
	var reverted int
	err := row.Scan(&item.ID, &item.UserID, &item.WorkspaceID, &item.RunID, &item.Path, &item.Kind, &item.ToPath, &item.BeforeHash, &item.AfterHash, &item.Added, &item.Removed, &item.Snapshot, &reverted, &item.CreatedAt)
	item.Reverted = reverted != 0
	return item, err
}

// RecordWorkspaceChange stores one change.
func (s *Service) RecordWorkspaceChange(ctx context.Context, change WorkspaceChange) (WorkspaceChange, error) {
	if !s.extensions() {
		return WorkspaceChange{}, ErrUnavailable
	}
	buffer := make([]byte, 8)
	_, _ = rand.Read(buffer)
	change.ID = "wsc_" + hex.EncodeToString(buffer)
	change.CreatedAt = formatTime(time.Now())
	if change.RunID == "" {
		change.RunID = "manual"
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO ai_ws_changes (`+wsChangeColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?)`,
		change.ID, change.UserID, change.WorkspaceID, change.RunID, change.Path, change.Kind, change.ToPath, change.BeforeHash, change.AfterHash, change.Added, change.Removed, change.Snapshot, change.CreatedAt)
	return change, err
}

// WorkspaceChanges are the user's changes in a workspace, newest first;
// runID narrows them to one run.
func (s *Service) WorkspaceChanges(ctx context.Context, userID, workspaceID, runID string, limit int) ([]WorkspaceChange, error) {
	if !s.extensions() {
		return nil, ErrUnavailable
	}
	if limit <= 0 || limit > 2000 {
		limit = 500
	}
	query := `SELECT ` + wsChangeColumns + ` FROM ai_ws_changes WHERE user_id=? AND workspace_id=?`
	args := []any{userID, workspaceID}
	if strings.TrimSpace(runID) != "" {
		query += ` AND run_id=?`
		args = append(args, runID)
	}
	query += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkspaceChange{}
	for rows.Next() {
		item, err := scanWorkspaceChange(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// RunChanges are a run's changes in any of the user's workspaces, for the
// run's side panel.
func (s *Service) RunChanges(ctx context.Context, userID, runID string) ([]WorkspaceChange, error) {
	if !s.extensions() {
		return nil, ErrUnavailable
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+wsChangeColumns+` FROM ai_ws_changes WHERE user_id=? AND run_id=? ORDER BY created_at, id LIMIT 2000`, userID, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkspaceChange{}
	for rows.Next() {
		item, err := scanWorkspaceChange(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// MarkWorkspaceChangesReverted marks changes as put back.
func (s *Service) MarkWorkspaceChangesReverted(ctx context.Context, userID string, ids []string) error {
	if !s.extensions() {
		return ErrUnavailable
	}
	for _, id := range ids {
		if _, err := s.db.ExecContext(ctx, `UPDATE ai_ws_changes SET reverted=1 WHERE id=? AND user_id=?`, id, userID); err != nil {
			return err
		}
	}
	return nil
}

// WorkspaceChangeByID is one of the user's changes in a workspace.
func (s *Service) WorkspaceChangeByID(ctx context.Context, userID, workspaceID, id string) (WorkspaceChange, error) {
	if !s.extensions() {
		return WorkspaceChange{}, ErrUnavailable
	}
	return scanWorkspaceChange(s.db.QueryRowContext(ctx, `SELECT `+wsChangeColumns+` FROM ai_ws_changes WHERE id=? AND user_id=? AND workspace_id=?`, strings.TrimSpace(id), userID, workspaceID))
}
