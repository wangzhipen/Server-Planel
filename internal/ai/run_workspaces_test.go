package ai

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestConversationWorkspaces(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	if err := EnsureExtensionSchema(ctx, db); err != nil {
		t.Fatal(err)
	}
	service := NewService(db, Config{})
	service.SetExtensionsReady(true)
	now := formatTime(time.Now())
	for _, run := range []struct{ id, user, conversation string }{{"r1", "u1", "c1"}, {"r2", "u1", "c2"}, {"r3", "u2", "c1"}} {
		if _, err := db.ExecContext(ctx, `INSERT INTO ai_runs (id,user_id,role,conversation_id,host_id,kind,title,status,steps,waiting,todo,tokens,error,request,started_at,updated_at,finished_at) VALUES (?,?,'admin',?,'h1','chat','t','done',1,0,'',0,'','',?,?,'')`, run.id, run.user, run.conversation, now, now); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := service.SaveWorkspace(ctx, Workspace{UserID: "u1", HostID: "h1", Root: "/srv/shop", Git: true})
	if err != nil {
		t.Fatal(err)
	}
	other, err := service.SaveWorkspace(ctx, Workspace{UserID: "u1", HostID: "h1", Root: "/srv/blog"})
	if err != nil {
		t.Fatal(err)
	}
	service.NoteRunWorkspace(WithRequestID(ctx, "r1"), "u1", ws.ID)
	service.NoteRunWorkspace(WithRequestID(ctx, "r1"), "u1", ws.ID) // once
	service.NoteRunWorkspace(WithRequestID(ctx, "r2"), "u1", other.ID)
	service.NoteRunWorkspace(ctx, "u1", other.ID) // no run: nothing
	list, err := service.ConversationWorkspaces(ctx, "u1", "c1")
	if err != nil || len(list) != 1 || list[0].ID != ws.ID {
		t.Fatalf("c1: %+v %v", list, err)
	}
	if list, _ := service.ConversationWorkspaces(ctx, "u2", "c1"); len(list) != 0 {
		t.Fatalf("another user's conversation sees the workspace: %+v", list)
	}
	// The side panel offers the workspace before anything in it changed.
	panel, err := service.ConversationPanel(ctx, "u1", "c1")
	if err != nil || len(panel.Workspaces) != 1 || len(panel.Files) != 0 {
		t.Fatalf("panel: %+v %v", panel, err)
	}
	section := workspacePrompt(list)
	if !strings.Contains(section, "/srv/shop（git）") || !strings.Contains(section, "service_setup") || !strings.Contains(section, "第一次改动需要用户确认") {
		t.Fatalf("section:\n%s", section)
	}
	if workspacePrompt(nil) != "" {
		t.Fatal("a conversation without a workspace got the section")
	}
	built, err := (&AIContextBuilder{}).Build(ctx, AIContextBuildRequest{UserID: "u1", Workspaces: list, Messages: []ChatMessage{{Role: "user", Content: "hi"}}, Query: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(built.Messages[0]["content"], "## 工作区模式") {
		t.Fatal("the prompt lacks the workspace section")
	}
}

func TestRunWorkspaceDefaultsStayInScope(t *testing.T) {
	workspaces := []Workspace{
		{ID: "computer", HostID: "client:pc", Backend: WorkspaceOnClient},
		{ID: "other", HostID: "h2", Backend: WorkspaceOnHost},
		{ID: "selected", HostID: "h1", Backend: WorkspaceOnHost},
		{ID: "older", HostID: "h1", Backend: WorkspaceOnHost},
	}
	for host, want := range map[string]string{"h1": "selected", "h2": "other", "missing": "", "": ""} {
		if got := recentHostWorkspace(workspaces, host); got != want {
			t.Errorf("host %q workspace %q want %q", host, got, want)
		}
	}
	ctx := WithActiveWorkspace(context.Background(), "selected")
	input := ChatRequest{UserID: "u1", HostID: "h1", Messages: []ChatMessage{{Role: "user", Content: "修改登录按钮并测试"}}}
	tools := append(budgetFixture(), MCPTool{Name: "code_read"}, MCPTool{Name: "code_edit"}, MCPTool{Name: "run_test"})
	initial, _ := selectRunTools(ctx, tools, input)
	got := initiallyLoaded(initial)
	if !got["code_read"] || !got["code_edit"] || !got["run_test"] || got["project_write"] {
		t.Fatalf("follow-up lost the working folder: %v", got)
	}
	opened := map[string]any{"workspace": Workspace{ID: "opened", UserID: "u1", HostID: "h1"}}
	if next := useOpenedWorkspace(ctx, input, "ws_open", opened); ActiveWorkspace(next) != "opened" {
		t.Error("a new open must replace an inferred workspace")
	}
	input.WorkspaceID = "selected"
	if next := useOpenedWorkspace(ctx, input, "ws_open", opened); ActiveWorkspace(next) != "selected" {
		t.Error("a tool replaced an explicit picker choice")
	}
	input.WorkspaceID = ""
	input.UserID = "u2"
	if next := useOpenedWorkspace(ctx, input, "ws_open", opened); ActiveWorkspace(next) != "selected" {
		t.Error("adopted another user's workspace")
	}
}

func TestInvalidWorkspaceStopsBeforeChoosingHistory(t *testing.T) {
	ctx := context.Background()
	var calls atomic.Int32
	s, _ := scriptedTurn(t, func(n int, payload map[string]any) []providerToolCall {
		calls.Add(1)
		return nil
	})
	if err := EnsureExtensionSchema(ctx, s.db); err != nil {
		t.Fatal(err)
	}
	s.SetExtensionsReady(true)
	for _, ws := range []Workspace{{UserID: "user-2", HostID: "h1", Root: "/srv/other"}, {UserID: "user-1", HostID: "h2", Root: "/srv/other"}, {UserID: "user-1", HostID: "h1", Root: "/srv/removed"}} {
		saved, err := s.SaveWorkspace(ctx, ws)
		if err != nil {
			t.Fatal(err)
		}
		if ws.Root == "/srv/removed" {
			if err := s.ForgetWorkspace(ctx, ws.UserID, saved.ID); err != nil {
				t.Fatal(err)
			}
		}
		input := ChatRequest{ProviderID: "test", Model: "test-model", UserRole: "admin", HostID: "h1", WorkspaceID: saved.ID, Messages: []ChatMessage{{Role: "user", Content: "请审查当前项目"}}}
		if err := s.Stream(ctx, "user-1", input, io.Discard); err == nil || !strings.Contains(err.Error(), "工作区") {
			t.Errorf("%s on %s: %v", ws.Root, ws.HostID, err)
		}
	}
	if calls.Load() > 0 {
		t.Errorf("invalid project started %d provider requests", calls.Load())
	}
}

func TestWorkspaceFollowupTarget(t *testing.T) {
	for _, tc := range []struct {
		name, question, wantID      string
		offerOpen, failOpen, picked bool
	}{
		{"same-root", "修复 /srv/shop/src/main.go 并测试", "old", false, false, false},
		{"same-prefix", "修复 /srv/shop-v2 的登录错误并运行测试", "new", true, false, false},
		{"chinese-name", "修复 /srv/商城 的登录错误并运行测试", "new", true, false, false},
		{"chinese-suffix", "修复 /srv/shop新版 的登录错误并运行测试", "new", true, false, false},
		{"space-in-name", "修复 `/srv/shop staging` 项目并测试", "new", true, false, false},
		{"quoted-space-missing", "修改项目“/srv/shop 测试版”并测试", "", true, true, false},
		{"path-label", "修复项目路径:/srv/blog 的登录问题", "known", false, false, false},
		{"quoted-child", "fix '/srv/shop/main file.go' and run tests", "old", false, false, false},
		{"case-sensitive", "fix /srv/Shop and run tests", "new", true, false, false},
		{"known-root", "修复 /srv/blog 的登录错误并运行测试", "known", false, false, false},
		{"different-host", "修复 /srv/other 的登录错误并运行测试", "new", true, false, false},
		{"open-failed", "修复 /srv/missing 的登录错误并运行测试", "", true, true, false},
		{"picked", "修复登录错误并运行测试", "known", false, false, true},
		{"negative", "不要修改 /srv/other，修复当前项目", "old", false, false, false},
		{"web-path", "修复 https://example.org/srv/other 登录错误", "old", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			actual := map[string]string{"new": "new"}
			var writes atomic.Int32
			s, _ := scriptedTurn(t, func(n int, payload map[string]any) []providerToolCall {
				if n != 1 {
					return nil
				}
				open := false
				for _, tool := range payload["tools"].([]any) {
					open = open || tool.(map[string]any)["function"].(map[string]any)["name"] == providerFunctionName("ws_open")
				}
				if open != tc.offerOpen {
					t.Errorf("ws_open offered=%v want %v", open, tc.offerOpen)
				}
				write := providerToolCall{Name: "code_write", Arguments: map[string]any{"path": "main.go"}}
				if tc.offerOpen {
					return []providerToolCall{write, {Name: "ws_open"}, write}
				}
				return []providerToolCall{write}
			})
			if err := EnsureExtensionSchema(ctx, s.db); err != nil {
				t.Fatal(err)
			}
			s.SetExtensionsReady(true)
			c, err := s.CreateConversation(ctx, "user-1", "project", "h1")
			if err != nil {
				t.Fatal(err)
			}
			for i, project := range []struct{ id, host, root string }{
				{"known", "h1", "/srv/blog"}, {"other", "h2", "/srv/other"}, {"old", "h1", "/srv/shop"},
			} {
				ws, err := s.SaveWorkspace(ctx, Workspace{HostID: project.host, UserID: "user-1", Root: project.root})
				if err != nil {
					t.Fatal(err)
				}
				actual[project.id] = ws.ID
				s.insertRun(ctx, RunMeta{RunID: project.id, UserID: "user-1", HostID: project.host, ConversationID: c.ID}, time.Now())
				s.NoteRunWorkspace(WithRequestID(ctx, project.id), "user-1", ws.ID)
				// Windows clock ticks can be shared by several inserts.
				if _, err := s.db.Exec("UPDATE ai_run_workspaces SET created_at=? WHERE run_id=?", formatTime(time.Unix(int64(i), 0)), project.id); err != nil {
					t.Fatal(err)
				}
			}
			if used, err := s.ConversationWorkspaces(ctx, "user-1", c.ID); err != nil || len(used) != 3 || used[0].ID != actual["old"] {
				t.Fatalf("bad conversation fixture %+v %v", used, err)
			}
			s.SetLocalTools(func(context.Context, string, string, string, string) []LocalTool {
				return []LocalTool{
					{Name: "ws_open", ReadOnly: true, Run: func(ctx context.Context, call LocalCall) (any, error) {
						if ActiveWorkspace(ctx) != "" {
							t.Error("retained an old workspace while opening the new project")
						}
						if tc.failOpen {
							return nil, errors.New("missing directory")
						}
						return map[string]any{"workspace": Workspace{ID: "new", UserID: call.UserID, HostID: "h1"}}, nil
					}},
					{Name: "code_write", Parameters: map[string]any{"properties": map[string]any{"workspaceId": map[string]any{}}},
						ConfirmWhen: func(context.Context, LocalCall) bool { return false }, Run: func(ctx context.Context, call LocalCall) (any, error) {
							writes.Add(1)
							if got := ActiveWorkspace(ctx); got == "" || got != actual[tc.wantID] {
								t.Errorf("used old or unbound workspace %q, want %q", got, actual[tc.wantID])
							}
							return "ok", nil
						}},
					{Name: "code_read"}, {Name: "run_test"}, {Name: "extra"}, {Name: "extra2"}, {Name: "extra3"},
				}
			})
			input := ChatRequest{ProviderID: "test", Model: "test-model", UserRole: "admin", ConversationID: c.ID, HostID: "h1", Messages: []ChatMessage{{Role: "user", Content: tc.question}}}
			if tc.picked {
				input.WorkspaceID = actual["known"]
			}
			if err := s.Stream(ctx, "user-1", input, io.Discard); err != nil {
				t.Fatal(err)
			}
			if tc.failOpen && writes.Load() != 0 || !tc.failOpen && writes.Load() != 1 {
				t.Errorf("writes=%d", writes.Load())
			}
		})
	}
}
