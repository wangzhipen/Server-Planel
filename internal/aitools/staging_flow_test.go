package aitools

import (
	"context"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

func TestReviewModeStagesAndAccepts(t *testing.T) {
	deps, ws, dir := editDeps(t)
	ctx := ai.WithReviewEdits(ai.WithRequestID(context.Background(), "run1"), "c1")
	original := readLocal(t, dir, "src/main.go")
	edit, err := deps.codeEdit(ctx, wsCall(ws, map[string]any{"path": "src/main.go", "old": "func handleLogin() {}", "new": "func handleLogin() { check() }"}))
	if err != nil {
		t.Fatal(err)
	}
	if result := edit.(map[string]any); result["staged"] != true || readLocal(t, dir, "src/main.go") != original {
		t.Fatalf("review mode wrote the file: %+v", result)
	}
	// Reads and later edits see the staged version.
	read, err := deps.codeRead(ctx, wsCall(ws, map[string]any{"path": "src/main.go"}))
	if err != nil || !strings.Contains(toJSON(read), "check()") {
		t.Fatalf("read: %v %s", err, toJSON(read))
	}
	if _, err := deps.codeEdit(ctx, wsCall(ws, map[string]any{"path": "src/main.go", "old": "check()", "new": "check(); audit()"})); err != nil {
		t.Fatal(err)
	}
	listed, err := deps.WorkspaceStaged(context.Background(), "u1", "admin", ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	items := listed.(map[string]any)["staged"].([]map[string]any)
	if len(items) != 1 || items[0]["path"] != "src/main.go" {
		t.Fatalf("staged: %s", toJSON(listed))
	}
	id := items[0]["id"].(string)
	// The file changed on disk since it was staged: accepting is refused.
	if err := deps.workspaceWrite(dir+"/src/main.go", []byte(original+"// edited\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := deps.WorkspaceStagedDecide(context.Background(), "u1", "admin", ws.ID, id, true, nil, ""); err == nil {
		t.Fatal("accepted over a changed file")
	}
	if err := deps.workspaceWrite(dir+"/src/main.go", []byte(original)); err != nil {
		t.Fatal(err)
	}
	result, err := deps.WorkspaceStagedDecide(context.Background(), "u1", "admin", ws.ID, id, true, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readLocal(t, dir, "src/main.go"), "check(); audit()") || result.(map[string]any)["changeId"] == "" {
		t.Fatalf("accept: %s\n%s", toJSON(result), readLocal(t, dir, "src/main.go"))
	}
	if _, err := deps.WorkspaceStagedDecide(context.Background(), "u1", "admin", ws.ID, id, false, nil, ""); err == nil {
		t.Fatal("decided twice")
	}
	// The write is the staging run's change, so it can be undone like one.
	changes, _ := deps.AI.WorkspaceChanges(context.Background(), "u1", ws.ID, "", 10)
	if len(changes) == 0 || changes[0].RunID != "run1" {
		t.Fatalf("change record: %+v", changes)
	}
	// Rejecting leaves the file alone.
	if _, err := deps.codeWrite(ctx, wsCall(ws, map[string]any{"path": "docs/new.md", "content": "hello\n"})); err != nil {
		t.Fatal(err)
	}
	listed, _ = deps.WorkspaceStaged(context.Background(), "u1", "admin", ws.ID)
	items = listed.(map[string]any)["staged"].([]map[string]any)
	if len(items) != 1 || items[0]["kind"] != "create" {
		t.Fatalf("create staged: %s", toJSON(listed))
	}
	if _, err := deps.WorkspaceStagedDecide(context.Background(), "u1", "admin", ws.ID, items[0]["id"].(string), false, nil, "not needed"); err != nil {
		t.Fatal(err)
	}
	if readLocal(t, dir, "docs/new.md") != "<missing>" {
		t.Fatal("a rejected create was written")
	}
}
