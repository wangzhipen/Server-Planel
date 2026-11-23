package ai

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
)

// A workspace (AG3) is a project directory on a host the assistant works in:
// (host, root). Code tools take paths relative to its root and never leave
// it. The panel keeps which workspaces a user opened and what was found in
// them (languages, package manager, scripts, tools on the host).

const maxWorkspacesPerUser = 100

var ErrWorkspaceNotFound = errorText("workspace not found; open one with ws_open")

var workspaceTables = []string{
	`CREATE TABLE IF NOT EXISTS ai_workspaces (id TEXT PRIMARY KEY, user_id TEXT NOT NULL, host_id TEXT NOT NULL, root TEXT NOT NULL, owner TEXT NOT NULL, git INTEGER NOT NULL, writable INTEGER NOT NULL DEFAULT 0, detected TEXT NOT NULL, trusted TEXT NOT NULL, created_at TEXT NOT NULL, used_at TEXT NOT NULL, UNIQUE (user_id, host_id, root))`,
	`CREATE INDEX IF NOT EXISTS ai_workspaces_used ON ai_workspaces (user_id, used_at)`,
}

func init() {
	extensionTables = append(extensionTables, workspaceTables...)
	// DA0: where the workspace lives. "host" is a Linux host reached through
	// its Agent; "client" is a folder on the user's own computer, reached
	// through the Windows client (device_id).
	extensionColumns = append(extensionColumns,
		extensionColumn{"ai_workspaces", "backend TEXT NOT NULL DEFAULT 'host'"},
		extensionColumn{"ai_workspaces", "device_id TEXT NOT NULL DEFAULT ''"},
		// DA10: a worktree is a workspace of its own, made from a parent
		// workspace's repository for one task, on its own branch.
		extensionColumn{"ai_workspaces", "parent_id TEXT NOT NULL DEFAULT ''"},
		extensionColumn{"ai_workspaces", "branch TEXT NOT NULL DEFAULT ''"},
		// DA11: the command sandbox of a host workspace ("", on, nonet).
		extensionColumn{"ai_workspaces", "sandbox TEXT NOT NULL DEFAULT ''"},
	)
}

// Workspace backends.
const (
	WorkspaceOnHost   = "host"
	WorkspaceOnClient = "client"
)

// ClientWorkspaceHost is the host_id a client workspace is stored under, so
// the same folder path on two computers stays two workspaces.
func ClientWorkspaceHost(deviceID string) string { return "client:" + deviceID }

// clientRootPattern is an absolute Windows folder (C:\code\shop).
var clientRootPattern = regexp.MustCompile(`^[A-Za-z]:[\\/]`)

type Workspace struct {
	ID     string `json:"id"`
	UserID string `json:"-"`
	HostID string `json:"hostId"`
	Root   string `json:"root"`
	Owner  string `json:"owner"`
	Git    bool   `json:"git"`
	// Writable: the user let the assistant change files here without asking
	// each time (AG4); every change is snapshotted first.
	Writable bool           `json:"writable"`
	Detected map[string]any `json:"detected"`
	// Trusted are commands the user let the assistant run here without
	// asking again (AG4).
	Trusted   []string `json:"trusted"`
	CreatedAt string   `json:"createdAt"`
	UsedAt    string   `json:"usedAt"`
	// Backend is WorkspaceOnHost or WorkspaceOnClient; DeviceID names the
	// computer of a client workspace.
	Backend  string `json:"backend"`
	DeviceID string `json:"deviceId,omitempty"`
	// ParentID and Branch are set on a worktree (DA10): the workspace it was
	// made from and the branch it works on.
	ParentID string `json:"parentId,omitempty"`
	Branch   string `json:"branch,omitempty"`
	// Sandbox runs the workspace's commands in bwrap or systemd-run (DA11):
	// "" off, SandboxOn, or SandboxNoNet without network.
	Sandbox string `json:"sandbox,omitempty"`
}

// Command sandbox modes of a host workspace (DA11, D14).
const (
	SandboxOff   = ""
	SandboxOn    = "on"
	SandboxNoNet = "nonet"
)

const workspaceColumns = `id, user_id, host_id, root, owner, git, writable, detected, trusted, created_at, used_at, backend, device_id, parent_id, branch, sandbox`

type rowScanner interface{ Scan(...any) error }

func scanWorkspace(row rowScanner) (Workspace, error) {
	var item Workspace
	var git, writable int
	var detected, trusted string
	if err := row.Scan(&item.ID, &item.UserID, &item.HostID, &item.Root, &item.Owner, &git, &writable, &detected, &trusted, &item.CreatedAt, &item.UsedAt, &item.Backend, &item.DeviceID, &item.ParentID, &item.Branch, &item.Sandbox); err != nil {
		return Workspace{}, err
	}
	item.Git, item.Writable = git != 0, writable != 0
	_ = json.Unmarshal([]byte(detected), &item.Detected)
	_ = json.Unmarshal([]byte(trusted), &item.Trusted)
	if item.Detected == nil {
		item.Detected = map[string]any{}
	}
	if item.Trusted == nil {
		item.Trusted = []string{}
	}
	if item.Backend == "" {
		item.Backend = WorkspaceOnHost
	}
	return item, nil
}

// SaveWorkspace records a workspace the user opened, or refreshes what is
// known about one opened before (same host and root).
func (s *Service) SaveWorkspace(ctx context.Context, input Workspace) (Workspace, error) {
	if !s.extensions() {
		return Workspace{}, ErrUnavailable
	}
	input.UserID, input.HostID, input.Root = strings.TrimSpace(input.UserID), strings.TrimSpace(input.HostID), strings.TrimSpace(input.Root)
	switch input.Backend {
	case "", WorkspaceOnHost:
		input.Backend, input.DeviceID = WorkspaceOnHost, ""
		if !strings.HasPrefix(input.Root, "/") {
			return Workspace{}, ErrInvalid
		}
	case WorkspaceOnClient:
		input.DeviceID = strings.TrimSpace(input.DeviceID)
		if !clientDeviceID.MatchString(input.DeviceID) || !clientRootPattern.MatchString(input.Root) {
			return Workspace{}, ErrInvalid
		}
		input.HostID = ClientWorkspaceHost(input.DeviceID)
	default:
		return Workspace{}, ErrInvalid
	}
	if input.UserID == "" || input.HostID == "" || len(input.Root) > 1024 {
		return Workspace{}, ErrInvalid
	}
	detected, _ := json.Marshal(input.Detected)
	now := formatTime(time.Now())
	git := 0
	if input.Git {
		git = 1
	}
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM ai_workspaces WHERE user_id=? AND host_id=? AND root=?`, input.UserID, input.HostID, input.Root).Scan(&id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		var count int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_workspaces WHERE user_id=?`, input.UserID).Scan(&count); err != nil {
			return Workspace{}, err
		}
		if count >= maxWorkspacesPerUser {
			// The one unused the longest makes room.
			_, _ = s.db.ExecContext(ctx, `DELETE FROM ai_workspaces WHERE id IN (SELECT id FROM ai_workspaces WHERE user_id=? ORDER BY used_at ASC LIMIT 1)`, input.UserID)
		}
		buffer := make([]byte, 8)
		_, _ = rand.Read(buffer)
		id = "ws_" + hex.EncodeToString(buffer)
		if _, err := s.db.ExecContext(ctx, `INSERT INTO ai_workspaces (`+workspaceColumns+`) VALUES (?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, id, input.UserID, input.HostID, input.Root, input.Owner, git, string(detected), "[]", now, now, input.Backend, input.DeviceID, "", "", ""); err != nil {
			return Workspace{}, err
		}
	case err != nil:
		return Workspace{}, err
	default:
		if _, err := s.db.ExecContext(ctx, `UPDATE ai_workspaces SET owner=?, git=?, detected=?, used_at=? WHERE id=?`, input.Owner, git, string(detected), now, id); err != nil {
			return Workspace{}, err
		}
	}
	return s.Workspace(ctx, input.UserID, id)
}

// Workspaces are the user's workspaces, the most recently used first.
func (s *Service) Workspaces(ctx context.Context, userID string) ([]Workspace, error) {
	if !s.extensions() {
		return nil, ErrUnavailable
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+workspaceColumns+` FROM ai_workspaces WHERE user_id=? ORDER BY used_at DESC, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Workspace{}
	for rows.Next() {
		item, err := scanWorkspace(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// Workspace is one of the user's workspaces.
func (s *Service) Workspace(ctx context.Context, userID, id string) (Workspace, error) {
	if !s.extensions() {
		return Workspace{}, ErrUnavailable
	}
	item, err := scanWorkspace(s.db.QueryRowContext(ctx, `SELECT `+workspaceColumns+` FROM ai_workspaces WHERE id=? AND user_id=?`, strings.TrimSpace(id), userID))
	if errors.Is(err, sql.ErrNoRows) {
		return Workspace{}, ErrWorkspaceNotFound
	}
	return item, err
}

// TouchWorkspace marks a workspace as just used.
func (s *Service) TouchWorkspace(ctx context.Context, userID, id string) {
	if s.extensions() {
		_, _ = s.db.ExecContext(ctx, `UPDATE ai_workspaces SET used_at=? WHERE id=? AND user_id=?`, formatTime(time.Now()), id, userID)
	}
}

// ForgetWorkspace removes the panel's record of a workspace; nothing on the
// host changes.
func (s *Service) ForgetWorkspace(ctx context.Context, userID, id string) error {
	if !s.extensions() {
		return ErrUnavailable
	}
	result, err := s.db.ExecContext(ctx, `DELETE FROM ai_workspaces WHERE id=? AND user_id=?`, strings.TrimSpace(id), userID)
	if err != nil {
		return err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return ErrWorkspaceNotFound
	}
	return nil
}

// SetWorkspaceSandbox turns the command sandbox of a host workspace on,
// on without network, or off (DA11). Worktrees made later inherit it.
func (s *Service) SetWorkspaceSandbox(ctx context.Context, userID, id, mode string) (Workspace, error) {
	if !s.extensions() {
		return Workspace{}, ErrUnavailable
	}
	mode = strings.TrimSpace(mode)
	if mode != SandboxOff && mode != SandboxOn && mode != SandboxNoNet {
		return Workspace{}, ErrInvalid
	}
	ws, err := s.Workspace(ctx, userID, id)
	if err != nil {
		return Workspace{}, err
	}
	if ws.Backend == WorkspaceOnClient && mode != SandboxOff {
		return Workspace{}, ErrSandboxClient
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE ai_workspaces SET sandbox=? WHERE id=? AND user_id=?`, mode, id, userID); err != nil {
		return Workspace{}, err
	}
	ws.Sandbox = mode
	return ws, nil
}

// ErrSandboxClient: folders on the person's own computer have no sandbox.
var ErrSandboxClient = errorText("本机文件夹没有命令沙箱：沙箱只用于 Linux 主机上的工作区")

// SetWorkspaceWritable records that the user let the assistant change files
// in the workspace.
func (s *Service) SetWorkspaceWritable(ctx context.Context, userID, id string, writable bool) error {
	if !s.extensions() {
		return ErrUnavailable
	}
	value := 0
	if writable {
		value = 1
	}
	_, err := s.db.ExecContext(ctx, `UPDATE ai_workspaces SET writable=? WHERE id=? AND user_id=?`, value, id, userID)
	return err
}

// TrustWorkspaceCommand lets a command the user approved once run again in
// the workspace without asking (decision D2).
func (s *Service) TrustWorkspaceCommand(ctx context.Context, userID, id, command string) error {
	ws, err := s.Workspace(ctx, userID, id)
	if err != nil {
		return err
	}
	command = strings.TrimSpace(command)
	for _, existing := range ws.Trusted {
		if existing == command {
			return nil
		}
	}
	trusted := append(ws.Trusted, command)
	if len(trusted) > 50 {
		trusted = trusted[len(trusted)-50:]
	}
	encoded, _ := json.Marshal(trusted)
	_, err = s.db.ExecContext(ctx, `UPDATE ai_workspaces SET trusted=? WHERE id=? AND user_id=?`, string(encoded), id, userID)
	return err
}

// RequestIDFrom is the run (request) a tool call belongs to, or "".
func RequestIDFrom(ctx context.Context) string { return requestID(ctx) }
