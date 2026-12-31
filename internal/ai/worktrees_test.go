package ai

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestWritingAgentsGetWorktrees(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	parent, err := s.SaveWorkspace(ctx, Workspace{UserID: "u1", HostID: "h1", Root: "/srv/shop", Owner: "deploy", Git: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetWorkspaceWritable(ctx, "u1", parent.ID, true); err != nil {
		t.Fatal(err)
	}
	parent, _ = s.Workspace(ctx, "u1", parent.ID)
	var made atomic.Int32
	s.SetWorktreeMaker(func(ctx context.Context, userID, role string, from Workspace, task string) (Workspace, error) {
		made.Add(1)
		return s.SaveWorktree(ctx, from, WorktreeRoot(from, task), WorktreeBranchPrefix+task, nil)
	})
	var writers, peak atomic.Int32
	var expectTrees atomic.Bool
	expectTrees.Store(true)
	var mu sync.Mutex
	active := map[string]string{}
	prompts := map[string]string{}
	runner := func(ctx context.Context, userID string, request ChatRequest, observe func(streamEvent)) (string, []string, error) {
		if request.SubAgent.Writes {
			now := writers.Add(1)
			defer writers.Add(-1)
			for old := peak.Load(); now > old && !peak.CompareAndSwap(old, now); old = peak.Load() {
			}
			time.Sleep(60 * time.Millisecond)
		}
		mu.Lock()
		active[request.Messages[0].Content] = ActiveWorkspace(ctx)
		prompts[request.Messages[0].Content] = request.SubAgent.Prompt
		if expectTrees.Load() && request.SubAgent.Writes && (len(request.SubAgent.Workspaces) != 1 || request.SubAgent.Workspaces[0].ParentID != parent.ID) {
			t.Errorf("writer workspaces: %+v", request.SubAgent.Workspaces)
		}
		mu.Unlock()
		return "done", nil, nil
	}
	runCtx := WithActiveWorkspace(withRunConversation(WithRequestID(ctx, "run-1"), "conv-1"), parent.ID)
	tasks := []any{
		map[string]any{"agent": "general", "task": "one", "title": "Fix login"},
		map[string]any{"agent": "general", "task": "two", "title": "Fix login"},
		map[string]any{"agent": "explore", "task": "three"},
	}
	out, err := s.runAgentTasks(runCtx, LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{"tasks": tasks}}, runner)
	if err != nil {
		t.Fatal(err)
	}
	rows := out.(map[string]any)["agents"].([]AgentResult)
	if made.Load() != 2 || peak.Load() != 2 {
		t.Fatalf("made %d worktrees, %d writers at once", made.Load(), peak.Load())
	}
	if rows[0].Worktree == nil || rows[1].Worktree == nil || rows[0].Worktree.Branch == rows[1].Worktree.Branch || rows[2].Worktree != nil {
		t.Fatalf("worktrees: %+v %+v %+v", rows[0].Worktree, rows[1].Worktree, rows[2].Worktree)
	}
	if !strings.HasPrefix(rows[0].Worktree.Branch, "sp/fix-login-") || !strings.Contains(rows[0].Next, "ws_worktree_merge") {
		t.Fatalf("row: %+v", rows[0])
	}
	if active["one"] != rows[0].Worktree.WorkspaceID || active["three"] != parent.ID || !strings.Contains(prompts["one"], "worktree") {
		t.Fatalf("active %v prompts %v", active, prompts)
	}
	trees, _ := s.Worktrees(ctx, "u1", parent.ID)
	if len(trees) != 2 || !trees[0].Writable {
		t.Fatalf("stored: %+v", trees)
	}

	// Not writable: no worktree, the writers take turns.
	expectTrees.Store(false)
	_ = s.SetWorkspaceWritable(ctx, "u1", parent.ID, false)
	made.Store(0)
	peak.Store(0)
	if _, err := s.runAgentTasks(runCtx, LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{"tasks": tasks[:2]}}, runner); err != nil {
		t.Fatal(err)
	}
	if made.Load() != 0 || peak.Load() != 1 {
		t.Fatalf("read-only workspace: made %d, %d writers at once", made.Load(), peak.Load())
	}
}

func TestDelegationPinsActiveProject(t *testing.T) {
	s, _ := newTestService(t)
	ctx := withRunConversation(context.Background(), "conv")
	project, err := s.SaveWorkspace(ctx, Workspace{UserID: "u", HostID: "host", Root: "/srv/current", Git: true})
	if err != nil {
		t.Fatal(err)
	}
	other := Workspace{ID: "other", HostID: "host", Writable: true, Git: true}
	if ws, ok := agentWorktreeParent(WithActiveWorkspace(ctx, "gone"), []Workspace{other}); ok {
		t.Errorf("missing selected project fell back to %q", ws.ID)
	}
	ctx = WithRunWorkspaces(ctx, []Workspace{other, project})
	call := LocalCall{UserID: "u", Role: "admin", HostID: "host", Arguments: map[string]any{"agent": "general", "task": "review source"}}
	runs := 0
	run := func(ctx context.Context, uid string, req ChatRequest, observe func(streamEvent)) (string, []string, error) {
		runs++
		scoped, ok := RunWorkspacesOf(ctx)
		if !ok || len(scoped) != 1 || scoped[0].ID != project.ID || len(req.SubAgent.Workspaces) != 1 || req.SubAgent.Workspaces[0].ID != project.ID {
			t.Errorf("different project in child: %+v %+v", scoped, req.SubAgent.Workspaces)
		}
		return "没有修改文件，未测试", []string{"code_read"}, nil
	}
	selected := WithActiveWorkspace(ctx, project.ID)
	out, err := s.runAgentTasks(selected, call, run)
	if err != nil {
		t.Fatal(err)
	}
	obj := out.(map[string]any)
	row := obj["agents"].([]AgentResult)[0]
	note, _ := obj["note"].(string)
	if row.Status != "done" || row.Next == "" || !strings.Contains(note, "验收") {
		t.Errorf("no handoff to parent: %+v", obj)
	}
	badHost := call
	badHost.HostID = "different"
	for _, tc := range []struct {
		ctx  context.Context
		call LocalCall
	}{
		{WithActiveWorkspace(ctx, "gone"), call},
		{context.WithValue(ctx, workspaceOpenRequiredKey{}, true), call},
		{selected, badHost},
	} {
		if _, err := s.runAgentTasks(tc.ctx, tc.call, run); err == nil {
			t.Errorf("started a mis-scoped batch")
		}
	}
	if runs != 1 {
		t.Errorf("ran %d children", runs)
	}
}

func TestStoppedQueuedAgentDoesNotMakeWorktree(t *testing.T) {
	s, _ := newTestService(t)
	ctx := withRunConversation(context.Background(), "conv")
	ws, err := s.SaveWorkspace(ctx, Workspace{UserID: "u", HostID: "h", Root: "/srv/code", Git: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetWorkspaceWritable(ctx, "u", ws.ID, true); err != nil {
		t.Fatal(err)
	}
	ctx = WithActiveWorkspace(ctx, ws.ID)
	var made atomic.Int32
	s.SetWorktreeMaker(func(ctx context.Context, uid, role string, from Workspace, task string) (Workspace, error) {
		made.Add(1)
		return Workspace{ID: "tree", ParentID: from.ID, HostID: from.HostID}, nil
	})
	tasks := []any{map[string]any{"agent": "general", "task": "one"}, map[string]any{"agent": "general", "task": "two"}}
	run := func(ctx context.Context, uid string, req ChatRequest, observe func(streamEvent)) (string, []string, error) {
		for _, view := range s.SubAgents("u", "conv") {
			if view.Status == "queued" {
				if err := s.StopSubAgent("u", "conv", view.ID); err != nil {
					t.Error(err)
				}
			}
		}
		return "reviewed", nil, nil
	}
	out, err := s.runAgentTasks(ctx, LocalCall{UserID: "u", HostID: "h", Arguments: map[string]any{"tasks": tasks, "concurrency": float64(1)}}, run)
	if err != nil {
		t.Fatal(err)
	}
	if made.Load() != 1 || out.(map[string]any)["statusCounts"].(map[string]int)["stopped"] != 1 {
		t.Fatalf("created %d worktrees, result %+v", made.Load(), out)
	}
}

func TestWorktreeLimitAndRecords(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	parent, _ := s.SaveWorkspace(ctx, Workspace{UserID: "u1", HostID: "h1", Root: "/srv/shop", Git: true})
	for index := 0; index < MaxWorktrees; index++ {
		task := "t" + string(rune('a'+index))
		if _, err := s.SaveWorktree(ctx, parent, WorktreeRoot(parent, task), "sp/"+task, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.SaveWorktree(ctx, parent, WorktreeRoot(parent, "extra"), "sp/extra", nil); err != ErrWorktreeLimit {
		t.Fatalf("limit: %v", err)
	}
	trees, _ := s.Worktrees(ctx, "u1", parent.ID)
	if len(trees) != MaxWorktrees || trees[0].Branch == "" {
		t.Fatalf("trees: %d", len(trees))
	}
	if _, err := s.SaveWorktree(ctx, trees[0], WorktreeRoot(trees[0], "x"), "sp/x", nil); err != ErrInvalid {
		t.Fatalf("worktree of a worktree: %v", err)
	}
	if other, _ := s.Worktrees(ctx, "u2", parent.ID); len(other) != 0 {
		t.Fatal("another user sees the worktrees")
	}
}

func TestReviewFindings(t *testing.T) {
	s := &Service{}
	tool := s.reviewTool()
	out, err := tool.Run(context.Background(), LocalCall{Arguments: map[string]any{"scope": "uncommitted", "findings": []any{
		map[string]any{"severity": "low", "title": "naming"},
		map[string]any{"severity": "high", "title": "SQL injection", "file": "db.go", "line": float64(12)},
		map[string]any{"severity": "medium", "title": "missing test"},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	findings := out.(map[string]any)["findings"].([]ReviewFinding)
	if findings[0].Severity != "high" || findings[0].Line != 12 || findings[2].Severity != "low" {
		t.Fatalf("order: %+v", findings)
	}
	if _, err := tool.Run(context.Background(), LocalCall{Arguments: map[string]any{"findings": []any{map[string]any{"severity": "urgent", "title": "x"}}}}); err == nil {
		t.Fatal("bad severity accepted")
	}
}

func TestGitTokens(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	if _, err := s.SaveGitToken(ctx, "u1", "github", "ghp_abcdefgh1234", "octo"); err != ErrGitTokenBox {
		t.Fatalf("without a key: %v", err)
	}
	box, _ := NewSecretBox("MDEyMzQ1Njc4OTAxMjM0NTY3ODkwMTIzNDU2Nzg5MDE=")
	s.SetGitTokenBox(box)
	if _, err := s.SaveGitToken(ctx, "u1", "gitlab", "x", ""); err != ErrGitPlatform {
		t.Fatalf("gitlab: %v", err)
	}
	if _, err := s.SaveGitToken(ctx, "u1", "github", "ghp_abcdefgh1234", "octo"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveGitToken(ctx, "u1", "github", "ghp_zzzzzzzz9999", "octo"); err != nil {
		t.Fatal(err)
	}
	list, _ := s.GitTokens(ctx, "u1")
	if len(list) != 1 || list[0].Hint != "••••9999" || list[0].Login != "octo" {
		t.Fatalf("list: %+v", list)
	}
	if token, err := s.GitToken(ctx, "u1", "github"); err != nil || token != "ghp_zzzzzzzz9999" {
		t.Fatalf("open: %q %v", token, err)
	}
	if _, err := s.GitToken(ctx, "u2", "github"); err != ErrGitTokenMissing {
		t.Fatalf("another user: %v", err)
	}
	if err := s.DeleteGitToken(ctx, "u1", "github"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GitToken(ctx, "u1", "github"); err != ErrGitTokenMissing {
		t.Fatalf("after delete: %v", err)
	}
}
