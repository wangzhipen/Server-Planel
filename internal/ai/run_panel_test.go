package ai

import (
	"context"
	"database/sql"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestFoldChanges(t *testing.T) {
	changes := []WorkspaceChange{
		{ID: "1", WorkspaceID: "w", Path: "a.go", Kind: "edit", Added: 3, Removed: 1, CreatedAt: "1"},
		{ID: "2", WorkspaceID: "w", Path: "new.go", Kind: "create", Added: 10, CreatedAt: "2"},
		{ID: "3", WorkspaceID: "w", Path: "a.go", Kind: "edit", Added: 2, Removed: 2, CreatedAt: "3"},
		{ID: "4", WorkspaceID: "w", Path: "new.go", Kind: "edit", Added: 1, CreatedAt: "4"},
		{ID: "5", WorkspaceID: "w", Path: "tmp.txt", Kind: "create", Added: 1, CreatedAt: "5"},
		{ID: "6", WorkspaceID: "w", Path: "tmp.txt", Kind: "delete", Removed: 1, CreatedAt: "6"},
		{ID: "7", WorkspaceID: "w", Path: "old.js", Kind: "delete", Removed: 44, CreatedAt: "7"},
		{ID: "8", WorkspaceID: "w", Path: "b.txt", Kind: "move", ToPath: "c.txt", CreatedAt: "8"},
	}
	files := foldChanges(changes)
	got := map[string]PanelFile{}
	for _, file := range files {
		got[file.Path] = file
	}
	if len(files) != 4 || files[0].Path != "b.txt" {
		t.Fatalf("files: %+v", files)
	}
	if a := got["a.go"]; a.Kind != "M" || a.Added != 5 || a.Removed != 3 || len(a.ChangeIDs) != 2 {
		t.Fatalf("a.go: %+v", a)
	}
	if n := got["new.go"]; n.Kind != "A" || n.Added != 11 {
		t.Fatalf("new.go stays added after an edit: %+v", n)
	}
	if _, ok := got["tmp.txt"]; ok {
		t.Fatal("a file created and deleted again is listed")
	}
	if got["old.js"].Kind != "D" || got["b.txt"].Kind != "R" || got["b.txt"].ToPath != "c.txt" {
		t.Fatalf("delete / move: %+v", got)
	}
}

func TestConversationPanel(t *testing.T) {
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
	if panel, err := service.ConversationPanel(ctx, "u1", "c1"); err != nil || panel.Run != nil || len(panel.Files) != 0 {
		t.Fatalf("empty conversation: %+v %v", panel, err)
	}
	earlier, later := formatTime(time.Now().Add(-time.Hour)), formatTime(time.Now())
	for _, run := range []struct{ id, user, conversation, started string }{{"r1", "u1", "c1", earlier}, {"r2", "u1", "c1", later}, {"r3", "u2", "c1", later}, {"r4", "u1", "c2", later}} {
		if _, err := db.ExecContext(ctx, `INSERT INTO ai_runs (id,user_id,role,conversation_id,host_id,kind,title,status,steps,waiting,todo,tokens,error,request,started_at,updated_at,finished_at) VALUES (?,?,'admin',?,'h1','chat','t','done',2,0,'',100,'','',?,?,'')`, run.id, run.user, run.conversation, run.started, run.started); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := service.SaveWorkspace(ctx, Workspace{UserID: "u1", HostID: "h1", Root: "/srv/app"})
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []WorkspaceChange{
		{UserID: "u1", WorkspaceID: ws.ID, RunID: "r1", Path: "a.go", Kind: "edit", Added: 1, Removed: 1},
		{UserID: "u1", WorkspaceID: ws.ID, RunID: "r2", Path: "a.go", Kind: "edit", Added: 2},
		{UserID: "u1", WorkspaceID: ws.ID, RunID: "r4", Path: "other.go", Kind: "edit", Added: 9},
		{UserID: "u2", WorkspaceID: ws.ID, RunID: "r3", Path: "theirs.go", Kind: "edit", Added: 9},
	} {
		if _, err := service.RecordWorkspaceChange(ctx, change); err != nil {
			t.Fatal(err)
		}
	}
	_, _ = db.ExecContext(ctx, `INSERT INTO ai_run_checkpoints (run_id, seq, user_id, summary, todos, notes, tokens_before, tokens_after, created_at) VALUES ('r2', 1, 'u1', 's', '[]', '[]', 10, 5, ?)`, later)
	panel, err := service.ConversationPanel(ctx, "u1", "c1")
	if err != nil {
		t.Fatal(err)
	}
	if panel.Run == nil || panel.Run.ID != "r2" || panel.Runs != 2 || panel.Compactions != 1 {
		t.Fatalf("run: %+v", panel)
	}
	if len(panel.Files) != 1 || panel.Files[0].Path != "a.go" || panel.Added != 3 || panel.Removed != 1 || len(panel.Workspaces) != 1 {
		t.Fatalf("files: %+v", panel)
	}
	// Reverted changes leave the list.
	if err := service.MarkWorkspaceChangesReverted(ctx, "u1", panel.Files[0].ChangeIDs); err != nil {
		t.Fatal(err)
	}
	if panel, _ := service.ConversationPanel(ctx, "u1", "c1"); len(panel.Files) != 0 {
		t.Fatalf("reverted files still listed: %+v", panel.Files)
	}
}
