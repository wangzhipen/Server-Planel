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

// Workspace previews (AG6): /ai-preview/{token}/ serves a workspace's built
// files, or proxies to a dev server on the host's loopback through the
// Agent tunnel. The token is the only key (the panel session is not sent to
// previews), bound to the user and workspace, for two hours.

const PreviewLifetime = 2 * time.Hour

var ErrPreviewNotFound = errorText("preview not found or expired")

var previewTables = []string{
	`CREATE TABLE IF NOT EXISTS ai_previews (token TEXT PRIMARY KEY, user_id TEXT NOT NULL, role TEXT NOT NULL, workspace_id TEXT NOT NULL, host_id TEXT NOT NULL, kind TEXT NOT NULL, dir TEXT NOT NULL, port INTEGER NOT NULL, job_id TEXT NOT NULL, keep_prefix INTEGER NOT NULL, command TEXT NOT NULL, created_at TEXT NOT NULL, expires_at TEXT NOT NULL)`,
	`CREATE INDEX IF NOT EXISTS ai_previews_ws ON ai_previews (user_id, workspace_id)`,
}

func init() { extensionTables = append(extensionTables, previewTables...) }

// Preview is one running preview.
type Preview struct {
	Token       string `json:"token"`
	UserID      string `json:"-"`
	Role        string `json:"-"`
	WorkspaceID string `json:"workspaceId"`
	HostID      string `json:"hostId"`
	// Kind is static (files under Dir) or dev (a server on 127.0.0.1:Port).
	Kind string `json:"kind"`
	Dir  string `json:"dir,omitempty"`
	Port int    `json:"port,omitempty"`
	// JobID is the background job running the dev server.
	JobID string `json:"jobId,omitempty"`
	// KeepPrefix: the dev server was started with /ai-preview/{token}/ as
	// its base, so requests are passed on with the prefix.
	KeepPrefix bool      `json:"keepPrefix"`
	Command    string    `json:"command,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
	ExpiresAt  time.Time `json:"expiresAt"`
}

// PreviewPrefix is the path a preview is served under.
func PreviewPrefix(token string) string { return "/ai-preview/" + token + "/" }

// NewPreviewToken is an unguessable preview key.
func NewPreviewToken() string {
	buffer := make([]byte, 16)
	_, _ = rand.Read(buffer)
	return hex.EncodeToString(buffer)
}

const previewColumns = `token, user_id, role, workspace_id, host_id, kind, dir, port, job_id, keep_prefix, command, created_at, expires_at`

func scanPreview(row rowScanner) (Preview, error) {
	var item Preview
	var keep int
	var created, expires string
	if err := row.Scan(&item.Token, &item.UserID, &item.Role, &item.WorkspaceID, &item.HostID, &item.Kind, &item.Dir, &item.Port, &item.JobID, &keep, &item.Command, &created, &expires); err != nil {
		return Preview{}, err
	}
	item.KeepPrefix, item.CreatedAt, item.ExpiresAt = keep != 0, parseTime(created), parseTime(expires)
	return item, nil
}

// SavePreview stores a preview; Token and the times are filled in when empty.
func (s *Service) SavePreview(ctx context.Context, item Preview) (Preview, error) {
	if !s.extensions() {
		return Preview{}, ErrUnavailable
	}
	if item.Token == "" {
		item.Token = NewPreviewToken()
	}
	now := time.Now()
	item.CreatedAt, item.ExpiresAt = now, now.Add(PreviewLifetime)
	keep := 0
	if item.KeepPrefix {
		keep = 1
	}
	_, _ = s.db.ExecContext(ctx, `DELETE FROM ai_previews WHERE expires_at < ?`, formatTime(now))
	_, err := s.db.ExecContext(ctx, `INSERT INTO ai_previews (`+previewColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		item.Token, item.UserID, item.Role, item.WorkspaceID, item.HostID, item.Kind, item.Dir, item.Port, item.JobID, keep, item.Command, formatTime(item.CreatedAt), formatTime(item.ExpiresAt))
	return item, err
}

// PreviewByToken is a preview that has not expired.
func (s *Service) PreviewByToken(ctx context.Context, token string) (Preview, error) {
	token = strings.TrimSpace(token)
	if !s.extensions() || len(token) != 32 {
		return Preview{}, ErrPreviewNotFound
	}
	item, err := scanPreview(s.db.QueryRowContext(ctx, `SELECT `+previewColumns+` FROM ai_previews WHERE token=?`, token))
	if errors.Is(err, sql.ErrNoRows) || (err == nil && time.Now().After(item.ExpiresAt)) {
		return Preview{}, ErrPreviewNotFound
	}
	return item, err
}

// WorkspacePreviews are the user's live previews of a workspace, newest first.
func (s *Service) WorkspacePreviews(ctx context.Context, userID, workspaceID string) ([]Preview, error) {
	if !s.extensions() {
		return nil, ErrUnavailable
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+previewColumns+` FROM ai_previews WHERE user_id=? AND workspace_id=? AND expires_at > ? ORDER BY created_at DESC`, userID, workspaceID, formatTime(time.Now()))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Preview{}
	for rows.Next() {
		item, err := scanPreview(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// DeletePreview ends a preview's token.
func (s *Service) DeletePreview(ctx context.Context, userID, token string) error {
	if !s.extensions() {
		return ErrUnavailable
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM ai_previews WHERE token=? AND user_id=?`, token, userID)
	return err
}
