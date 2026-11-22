package aitools

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

func TestProjectInstructions(t *testing.T) {
	deps, ws, dir := workspaceDeps(t)
	write := func(name, content string) {
		full := filepath.Join(dir, filepath.FromSlash(name))
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("AGENTS.md", "# Shop\nBuild: npm run build\n")
	write(".server-panel/PANEL.md", "Deploy with ws_deploy.\n")
	write("src/AGENTS.md", "Handlers live in src; keep them small.\n")
	files, err := deps.LoadProjectFiles(context.Background(), "admin", ws)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || files[0].Path != "AGENTS.md" || !strings.Contains(files[0].Text, "npm run build") || files[1].Path != ".server-panel/PANEL.md" || files[0].Truncated {
		t.Fatalf("files = %+v", files)
	}
	section := ai.ProjectPromptForTest([]ai.Workspace{ws}, map[string]ai.ProjectContext{ws.ID: {Files: files}})
	if !strings.Contains(section, "npm run build") || !strings.Contains(section, "不能放宽确认规则") {
		t.Fatalf("section:\n%s", section)
	}
	// Only the start of an overlong file is read.
	write("CLAUDE.md", strings.Repeat("x", 30<<10))
	files, _ = deps.LoadProjectFiles(context.Background(), "admin", ws)
	total := 0
	for _, file := range files {
		total += len(file.Text)
	}
	if total > ai.ProjectFilesLimit || !files[len(files)-1].Truncated {
		t.Fatalf("limit: %d bytes, %+v", total, files[len(files)-1].Truncated)
	}
	_ = os.Remove(filepath.Join(dir, "CLAUDE.md"))

	// The first file read in src brings src/AGENTS.md, once per run.
	ctx := ai.WithRequestID(context.Background(), "run-notes")
	read, err := deps.codeRead(ctx, wsCall(ws, map[string]any{"path": "src/main.go"}))
	if err != nil {
		t.Fatal(err)
	}
	out := read.(map[string]any)
	notes, _ := out["directoryNotes"].([]map[string]any)
	if len(notes) != 1 || notes[0]["path"] != "src/AGENTS.md" || !strings.Contains(out["content"].(string), "handleLogin") {
		t.Fatalf("read = %v", out)
	}
	read, _ = deps.codeRead(ctx, wsCall(ws, map[string]any{"path": "src/app.ts"}))
	if _, again := read.(map[string]any)["directoryNotes"]; again {
		t.Fatal("notes handed twice in one run")
	}

	// Editing an instruction file always asks, with the diff.
	if !deps.askForCodeChange(ctx, wsCall(ws, map[string]any{"path": "AGENTS.md"})) || !deps.askForCodeChange(ctx, wsCall(ws, map[string]any{"path": "src/CLAUDE.md"})) {
		t.Fatal("instruction file change did not ask")
	}
	if !isInstructionFile(".server-panel/PANEL.md") || isInstructionFile("docs/PANEL.md") || isInstructionFile("README.md") {
		t.Fatal("isInstructionFile")
	}
}

func TestWorkspaceMemory(t *testing.T) {
	deps, ws, _ := workspaceDeps(t)
	ctx := context.Background()
	saved, err := deps.saveMemory(ctx, wsCall(ws, map[string]any{"scope": "workspace", "content": "The API listens on port 3000"}))
	if err != nil {
		t.Fatal(err)
	}
	id := saved.(map[string]any)["id"].(string)
	again, _ := deps.saveMemory(ctx, wsCall(ws, map[string]any{"scope": "workspace", "content": "the API  listens on port 3000"}))
	if again.(map[string]any)["note"] != "already remembered" {
		t.Fatalf("duplicate = %v", again)
	}
	if _, err := deps.saveMemory(ctx, wsCall(ws, map[string]any{"scope": "workspace", "id": id, "content": "The API listens on port 3001"})); err != nil {
		t.Fatal(err)
	}
	list, err := deps.AI.WorkspaceMemories(ctx, "u1", ws.ID)
	if err != nil || len(list) != 1 || list[0].Content != "The API listens on port 3001" || list[0].Source != "assistant" {
		t.Fatalf("list = %+v %v", list, err)
	}
	// The person's own facts, and they stay with this user's workspace.
	if _, _, err := deps.AI.SaveWorkspaceMemory(ctx, "u1", ws.ID, "", "Deploys go out on Fridays", true); err != nil {
		t.Fatal(err)
	}
	if _, err := deps.AI.WorkspaceMemories(ctx, "u2", ws.ID); err == nil {
		t.Fatal("another user listed the workspace's memories")
	}
	if _, err := deps.saveMemory(ctx, wsCall(ws, map[string]any{"scope": "workspace", "content": "db password is hunter2"})); !errors.Is(err, ai.ErrMemorySensitive) {
		t.Fatalf("secret saved: %v", err)
	}
	if err := deps.AI.DeleteWorkspaceMemory(ctx, "u1", ws.ID, id); err != nil {
		t.Fatal(err)
	}
	if err := deps.AI.DeleteWorkspaceMemory(ctx, "u1", ws.ID, id); !errors.Is(err, ai.ErrWorkspaceMemoryMissing) {
		t.Fatalf("second delete = %v", err)
	}
	list, _ = deps.AI.WorkspaceMemories(ctx, "u1", ws.ID)
	if len(list) != 1 || list[0].Source != "user" {
		t.Fatalf("after delete = %+v", list)
	}
	section := ai.ProjectPromptForTest([]ai.Workspace{ws}, map[string]ai.ProjectContext{ws.ID: {Memories: list}})
	if !strings.Contains(section, "Deploys go out on Fridays（用户记下）") {
		t.Fatalf("section:\n%s", section)
	}
}
