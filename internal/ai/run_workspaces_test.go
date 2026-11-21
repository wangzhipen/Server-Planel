package ai

import (
	"context"
	"database/sql"
	"strings"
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
