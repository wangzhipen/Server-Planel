package aitools

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// editDeps is workspaceDeps with writes going to the local disk through sh,
// so the host paths the scripts use are the ones the write lands on.
func editDeps(t *testing.T) (*Deps, ai.Workspace, string) {
	t.Helper()
	deps, ws, dir := workspaceDeps(t)
	sh, _ := exec.LookPath("sh")
	deps.workspaceWrite = func(file string, data []byte) error {
		command := exec.Command(sh, "-c", `cat > "$1"`, "sh", file)
		command.Stdin = strings.NewReader(string(data))
		if output, err := command.CombinedOutput(); err != nil {
			return errors.New(string(output))
		}
		return nil
	}
	return deps, ws, dir
}

func readLocal(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	if err != nil {
		return "<missing>"
	}
	return string(data)
}

func TestWorkspaceEditAndRevert(t *testing.T) {
	deps, ws, dir := editDeps(t)
	ctx := ai.WithRequestID(context.Background(), "run1")
	tools := map[string]ai.LocalTool{}
	for _, tool := range deps.editTools() {
		tools[tool.Name] = tool
	}
	// The first change in a workspace asks; once the user allowed one, the
	// rest of the edits there do not.
	if !tools["code_edit"].ConfirmWhen(ctx, wsCall(ws, map[string]any{"path": "src/main.go"})) {
		t.Fatal("the first edit in a new workspace did not ask")
	}

	if _, err := deps.codeEdit(ctx, wsCall(ws, map[string]any{"path": "src/app.ts", "old": "x-not-there", "new": "y"})); err == nil {
		t.Fatal("an edit of missing text was applied")
	}
	edit, err := deps.codeEdit(ctx, wsCall(ws, map[string]any{"path": "src/main.go", "old": "func handleLogin() {}", "new": "func handleLogin() { check() }"}))
	if err != nil {
		t.Fatal(err)
	}
	result := edit.(map[string]any)
	if result["changeId"] == "" || result["added"] != 1 || result["removed"] != 1 || !strings.Contains(readLocal(t, dir, "src/main.go"), "check()") {
		t.Fatalf("edit: %+v\n%s", result, readLocal(t, dir, "src/main.go"))
	}
	if reloaded, _ := deps.AI.Workspace(ctx, "u1", ws.ID); !reloaded.Writable {
		t.Fatal("the workspace did not become writable after a change")
	}
	if tools["code_edit"].ConfirmWhen(ctx, wsCall(ws, map[string]any{"path": "src/main.go"})) {
		t.Fatal("an edit in a writable workspace still asked")
	}
	if !tools["code_delete"].ConfirmWhen(ctx, wsCall(ws, map[string]any{"path": "src", "recursive": true})) {
		t.Fatal("deleting a folder did not ask")
	}
	// A pinned hash that no longer matches is refused.
	if _, err := deps.codeEdit(ctx, wsCall(ws, map[string]any{"path": "src/main.go", "old": "check()", "new": "x()", "expectedHash": "0000"})); !errors.Is(err, errFileChanged) {
		t.Fatalf("a stale pinned hash: %v", err)
	}

	// multi_edit applies all or nothing.
	if _, err := deps.codeEdit(ctx, wsCall(ws, map[string]any{"path": "src/app.ts", "edits": []any{
		map[string]any{"old": "startApp", "new": "beginApp"},
		map[string]any{"old": "not in the file", "new": "z"},
	}})); err == nil || strings.Contains(readLocal(t, dir, "src/app.ts"), "beginApp") {
		t.Fatalf("a failed multi_edit changed the file: %v", err)
	}

	// Overwriting needs a read first; creating does not.
	if _, err := deps.codeWrite(ctx, wsCall(ws, map[string]any{"path": "README.md", "content": "new\n"})); err == nil {
		t.Fatal("an unread file was overwritten")
	}
	if _, err := deps.codeWrite(ctx, wsCall(ws, map[string]any{"path": "docs/new.md", "content": "hello\n"})); err != nil || readLocal(t, dir, "docs/new.md") != "hello\n" {
		t.Fatalf("create: %v", err)
	}
	if _, err := deps.codeRead(ctx, wsCall(ws, map[string]any{"path": "README.md"})); err != nil {
		t.Fatal(err)
	}
	if _, err := deps.codeWrite(ctx, wsCall(ws, map[string]any{"path": "README.md", "content": "# Rewritten\n"})); err != nil || readLocal(t, dir, "README.md") != "# Rewritten\n" {
		t.Fatalf("overwrite after read: %v", err)
	}
	// A masked .env read does not count as read.
	_, _ = deps.codeRead(ctx, wsCall(ws, map[string]any{"path": ".env"}))
	if _, err := deps.codeWrite(ctx, wsCall(ws, map[string]any{"path": ".env", "content": "DB_PASSWORD=***\n"})); err == nil {
		t.Fatal("a masked read let .env be overwritten")
	}
	if _, err := deps.codeWrite(ctx, wsCall(ws, map[string]any{"path": ".server-panel/x", "content": "x"})); err == nil {
		t.Fatal("the panel folder was written")
	}

	if _, err := deps.codeMove(ctx, wsCall(ws, map[string]any{"from": "long.txt", "to": "notes/long.txt"})); err != nil || readLocal(t, dir, "long.txt") != "<missing>" || readLocal(t, dir, "notes/long.txt") == "<missing>" {
		t.Fatalf("move: %v", err)
	}
	if _, err := deps.codeDelete(ctx, wsCall(ws, map[string]any{"path": "logo.png"})); err != nil || readLocal(t, dir, "logo.png") != "<missing>" {
		t.Fatalf("delete: %v", err)
	}
	if _, err := deps.codeDelete(ctx, wsCall(ws, map[string]any{"path": ".git"})); err == nil {
		t.Fatal(".git could be deleted")
	}

	listed, err := deps.wsChanges(ctx, wsCall(ws, nil))
	if err != nil {
		t.Fatal(err)
	}
	if text := strings.Join(changePaths(listed), ","); !strings.Contains(text, "src/main.go") || !strings.Contains(text, "logo.png") {
		t.Fatalf("changes: %+v", listed)
	}

	// Someone changes README after the AI did: revert skips it unless forced.
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Edited by hand\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	reverted, err := deps.wsRevert(ctx, wsCall(ws, map[string]any{"runId": "run1"}))
	if err != nil {
		t.Fatal(err)
	}
	out := jsonMap(reverted)
	if readLocal(t, dir, "src/main.go") != "package main\n\nfunc handleLogin() {}\n\ntype Server struct{}\n" ||
		readLocal(t, dir, "docs/new.md") != "<missing>" || readLocal(t, dir, "long.txt") == "<missing>" ||
		readLocal(t, dir, "notes/long.txt") != "<missing>" || !strings.HasPrefix(readLocal(t, dir, "logo.png"), "\x89PNG") {
		t.Fatalf("revert did not restore the files: %+v", out)
	}
	if skipped, _ := out["skipped"].([]any); readLocal(t, dir, "README.md") != "# Edited by hand\n" || len(skipped) != 1 {
		t.Fatalf("a file changed by hand was overwritten: %+v", out)
	}
	if _, err := deps.wsRevert(ctx, wsCall(ws, map[string]any{"paths": []any{"README.md"}, "force": true})); err != nil || readLocal(t, dir, "README.md") != "# Shop\nA small shop.\n" {
		t.Fatalf("forced revert: %v %q", err, readLocal(t, dir, "README.md"))
	}
	// The content a revert replaced is kept in the trash.
	trash, _ := filepath.Glob(filepath.Join(dir, ".server-panel", "trash", "*", "README.md"))
	if len(trash) == 0 {
		t.Fatal("the replaced content was not kept")
	}
}

// changePaths lists the paths in a ws_changes result.
func changePaths(value any) []string {
	out := []string{}
	items, _ := jsonMap(value)["changes"].([]any)
	for _, change := range items {
		if object, ok := change.(map[string]any); ok {
			out = append(out, field(object, "path"))
		}
	}
	return out
}

func TestWorkspaceCommands(t *testing.T) {
	deps, ws, dir := editDeps(t)
	ctx := ai.WithRequestID(context.Background(), "run2")
	tools := map[string]ai.LocalTool{}
	for _, tool := range deps.runTools() {
		tools[tool.Name] = tool
	}
	// Read-only commands run without asking; others ask once, then are
	// trusted in this workspace.
	if tools["run_command"].ConfirmWhen(ctx, wsCall(ws, map[string]any{"command": "ls -la"})) {
		t.Fatal("a read-only command asked")
	}
	command := "echo built > out.txt && echo done"
	if !tools["run_command"].ConfirmWhen(ctx, wsCall(ws, map[string]any{"command": command})) {
		t.Fatal("a writing command did not ask")
	}
	result, err := deps.runCommand(ctx, wsCall(ws, map[string]any{"command": command}))
	if err != nil {
		t.Fatal(err)
	}
	if got := result.(map[string]any); got["exitCode"] != 0 || got["output"] != "done" || strings.TrimSpace(readLocal(t, dir, "out.txt")) != "built" {
		t.Fatalf("run: %+v", got)
	}
	if tools["run_command"].ConfirmWhen(ctx, wsCall(ws, map[string]any{"command": command})) {
		t.Fatal("an approved command asked again")
	}
	failed, err := deps.runCommand(ctx, wsCall(ws, map[string]any{"command": "echo starting; echo 'Error: boom' >&2; exit 3", "cwd": "src"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := failed.(map[string]any); got["exitCode"] != 3 || !strings.Contains(field(got, "firstError"), "boom") {
		t.Fatalf("failing command: %+v", got)
	}
	if _, err := deps.runCommand(ctx, wsCall(ws, map[string]any{"command": "pwd", "cwd": "../.."})); err == nil {
		t.Fatal("a command ran outside the workspace")
	}

	// The standard commands come from what was detected.
	for kind, want := range map[string]string{"build": "npm run build", "test": "npm test"} {
		if got, err := standardCommand(ws, kind, ""); err != nil || got != want {
			t.Fatalf("%s: %q %v", kind, got, err)
		}
	}
	if _, err := standardCommand(ws, "build", "rm -rf /"); err == nil {
		t.Fatal("a target with spaces was accepted")
	}
	if got, err := standardCommand(ai.Workspace{Detected: map[string]any{"markers": []any{"go.mod"}}}, "test", "./internal/..."); err != nil || got != "go test ./internal/..." {
		t.Fatalf("go test target: %q %v", got, err)
	}
}

func TestWorkspaceGitCommit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	deps, ws, dir := editDeps(t)
	ctx := context.Background()
	git := func(args ...string) string {
		command := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		output, err := command.CombinedOutput()
		if err != nil {
			t.Skipf("git %v: %v %s", args, err, output)
		}
		return string(output)
	}
	git("init", "-q")
	git("config", "commit.gpgsign", "false")
	ws.Git = true
	result, err := deps.gitCommit(ctx, wsCall(ws, map[string]any{"message": "Add the shop", "paths": []any{"README.md", "src"}}))
	if err != nil {
		t.Fatal(err)
	}
	got := result.(map[string]any)
	if got["exitCode"] != 0 || got["commit"] == nil {
		t.Fatalf("commit: %+v", got)
	}
	message := git("log", "-1", "--format=%B")
	files := git("show", "--name-only", "--format=", "HEAD")
	if !strings.Contains(message, "Add the shop") || !strings.Contains(message, "Co-authored-by: Server Panel AI") || strings.Contains(files, "package.json") || !strings.Contains(files, "src/main.go") {
		t.Fatalf("commit content:\n%s\n%s", message, files)
	}
	if _, err := deps.gitBranch(ctx, wsCall(ws, map[string]any{"name": "--force"})); err == nil {
		t.Fatal("an option was accepted as a branch name")
	}
	branch, err := deps.gitBranch(ctx, wsCall(ws, map[string]any{"name": "feature/x", "checkout": true}))
	if err != nil || jsonMap(branch)["branch"] != "feature/x" || strings.TrimSpace(git("branch", "--show-current")) != "feature/x" {
		t.Fatalf("branch: %v %v", branch, err)
	}
}
