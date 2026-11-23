package ai

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
)

// Worktrees (DA10): a task gets a branch and a git worktree of its own under
// the parent workspace's .server-panel/worktrees/<task>, so a sub-agent (or
// an experiment) changes files there and not in the person's checkout. The
// worktree is stored as a workspace with ParentID and Branch, so every code
// tool works in it unchanged; when the task is done it is merged back or
// thrown away.

// MaxWorktrees is how many worktrees one workspace may have at a time.
const MaxWorktrees = 8

// WorktreeDir is where a workspace's worktrees live, relative to its root.
const WorktreeDir = ".server-panel/worktrees"

// WorktreeBranchPrefix starts the branch of every worktree the panel makes.
const WorktreeBranchPrefix = "sp/"

// worktreeTaskPattern is a task name usable as a folder and a branch part.
var worktreeTaskPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

var (
	// ErrWorktreeTask: the task name does not fit a folder and a branch.
	ErrWorktreeTask = errorText("worktree 的任务名只能用小写字母、数字和连字符，最多 40 个字符")
	// ErrWorktreeLimit: the workspace already has the most worktrees.
	ErrWorktreeLimit = errorText("这个工作区的 worktree 已经有 8 个了，先合并或丢弃一些")
	// ErrNotWorktree: the workspace is not a worktree.
	ErrNotWorktree = errorText("这个工作区不是 worktree")
)

// WorktreeTask turns free text into a task name: lower case, words joined
// by hyphens, at most 40 characters; "" when nothing usable is left.
func WorktreeTask(text string) string {
	var out strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(text)) {
		if out.Len() >= 40 {
			break
		}
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			out.WriteRune(r)
			dash = false
		case out.Len() > 0 && !dash:
			out.WriteByte('-')
			dash = true
		}
	}
	return strings.Trim(out.String(), "-")
}

// ValidWorktreeTask reports whether task can name a worktree.
func ValidWorktreeTask(task string) bool { return worktreeTaskPattern.MatchString(task) }

// WorktreeRoot is the folder of task's worktree in parent, in the parent's
// own path style (a Windows folder for a client workspace).
func WorktreeRoot(parent Workspace, task string) string {
	if parent.Backend == WorkspaceOnClient {
		return strings.TrimRight(parent.Root, `\/`) + `\` + strings.ReplaceAll(WorktreeDir, "/", `\`) + `\` + task
	}
	return strings.TrimRight(parent.Root, "/") + "/" + WorktreeDir + "/" + task
}

// SaveWorktree records a worktree made from parent. It starts with the
// parent's trust: writable if the parent is, and the same trusted commands,
// since it is the same project.
func (s *Service) SaveWorktree(ctx context.Context, parent Workspace, root, branch string, detected map[string]any) (Workspace, error) {
	if !s.extensions() {
		return Workspace{}, ErrUnavailable
	}
	if parent.ParentID != "" {
		return Workspace{}, ErrInvalid
	}
	existing, err := s.Worktrees(ctx, parent.UserID, parent.ID)
	if err != nil {
		return Workspace{}, err
	}
	known := false
	for _, item := range existing {
		known = known || item.Root == root
	}
	if !known && len(existing) >= MaxWorktrees {
		return Workspace{}, ErrWorktreeLimit
	}
	ws, err := s.SaveWorkspace(ctx, Workspace{UserID: parent.UserID, HostID: parent.HostID, Root: root, Owner: parent.Owner, Git: true, Detected: detected, Backend: parent.Backend, DeviceID: parent.DeviceID})
	if err != nil {
		return Workspace{}, err
	}
	writable := 0
	if parent.Writable {
		writable = 1
	}
	trusted, _ := json.Marshal(parent.Trusted)
	if parent.Trusted == nil {
		trusted = []byte("[]")
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE ai_workspaces SET parent_id=?, branch=?, writable=?, trusted=?, sandbox=? WHERE id=? AND user_id=?`, parent.ID, branch, writable, string(trusted), parent.Sandbox, ws.ID, parent.UserID); err != nil {
		return Workspace{}, err
	}
	return s.Workspace(ctx, parent.UserID, ws.ID)
}

// Worktrees are the worktrees made from a workspace, newest first.
func (s *Service) Worktrees(ctx context.Context, userID, parentID string) ([]Workspace, error) {
	if !s.extensions() {
		return nil, ErrUnavailable
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+workspaceColumns+` FROM ai_workspaces WHERE user_id=? AND parent_id=? ORDER BY created_at DESC, id`, userID, strings.TrimSpace(parentID))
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

// WorktreeMaker makes a worktree for a sub-agent that changes files (the
// workspace tools set it). It returns the new workspace.
type WorktreeMaker func(ctx context.Context, userID, role string, parent Workspace, task string) (Workspace, error)

// SetWorktreeMaker attaches the function that makes worktrees.
func (s *Service) SetWorktreeMaker(maker WorktreeMaker) {
	if s != nil {
		s.worktreeMaker = maker
	}
}

// agentWorktreeParent is the workspace a writing sub-agent's worktree is
// made from: the run's working folder if it is a git repository the person
// let the assistant change, otherwise the first such workspace. Worktrees
// are never made from worktrees.
func agentWorktreeParent(ctx context.Context, workspaces []Workspace) (Workspace, bool) {
	usable := func(ws Workspace) bool { return ws.Git && ws.Writable && ws.ParentID == "" }
	if active := ActiveWorkspace(ctx); active != "" {
		for _, ws := range workspaces {
			if ws.ID == active {
				return ws, usable(ws)
			}
		}
	}
	for _, ws := range workspaces {
		if usable(ws) {
			return ws, true
		}
	}
	return Workspace{}, false
}

// agentWorktree makes the worktree a writing sub-agent works in, or reports
// false when there is none to make (no maker, no usable repository, or it
// failed); the sub-agent then waits its turn as before.
func (s *Service) agentWorktree(ctx context.Context, call LocalCall, workspaces []Workspace, agentID, title string) (Workspace, bool) {
	if s.worktreeMaker == nil {
		return Workspace{}, false
	}
	parent, ok := agentWorktreeParent(ctx, workspaces)
	if !ok {
		return Workspace{}, false
	}
	task := WorktreeTask(title)
	if len(task) > 26 {
		task = strings.Trim(task[:26], "-")
	}
	if task == "" {
		task = "agent"
	}
	// The agent's id keeps two agents with the same title apart.
	task += "-" + strings.ToLower(agentID[len(agentID)-6:])
	made, err := s.worktreeMaker(ctx, call.UserID, call.Role, parent, task)
	if err != nil {
		return Workspace{}, false
	}
	return made, true
}

// withoutWorkspace is list without the workspace id.
func withoutWorkspace(list []Workspace, id string) []Workspace {
	out := make([]Workspace, 0, len(list))
	for _, ws := range list {
		if ws.ID != id {
			out = append(out, ws)
		}
	}
	return out
}

// worktreeNote tells a sub-agent it works in a worktree.
func worktreeNote(tree *AgentWorktree) string {
	if tree == nil {
		return ""
	}
	return "\n你在 git worktree " + tree.WorkspaceID + "（分支 " + tree.Branch + "）里工作：所有改动都写在这个工作区里，不影响用户的工作区。工具的 workspaceId 用 " + tree.WorkspaceID + "。不要提交，主 Agent 会检查后合并。"
}
