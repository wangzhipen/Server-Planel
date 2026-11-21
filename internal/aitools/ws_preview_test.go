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

func TestWorkspaceEditorSave(t *testing.T) {
	deps, ws, dir := editDeps(t)
	ctx := context.Background()
	loaded, err := deps.WorkspaceFile(ctx, "u1", "admin", ws.ID, "src/main.go", "")
	if err != nil {
		t.Fatal(err)
	}
	file := jsonMap(loaded)
	if !strings.Contains(field(file, "content"), "handleLogin") || field(file, "hash") == "" {
		t.Fatalf("load: %+v", file)
	}
	if binary, _ := jsonMap(must(deps.WorkspaceFile(ctx, "u1", "admin", ws.ID, "logo.png", "")))["binary"].(bool); !binary {
		t.Fatal("a binary file was offered as text")
	}
	// Another hand changes the file: saving with the old hash is a conflict.
	if err := os.WriteFile(filepath.Join(dir, "src", "main.go"), []byte("package main\n// edited elsewhere\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = deps.WorkspaceSave(ctx, "u1", "admin", ws.ID, "src/main.go", "package main\n", field(file, "hash"))
	var conflict SaveConflict
	if !errors.As(err, &conflict) || conflict.Current == "" {
		t.Fatalf("conflict: %v", err)
	}
	// Overwriting on purpose (no expected hash) saves and logs the change.
	saved, err := deps.WorkspaceSave(ctx, "u1", "admin", ws.ID, "src/main.go", "package main\n\nfunc mine() {}\n", "")
	if err != nil || readLocal(t, dir, "src/main.go") != "package main\n\nfunc mine() {}\n" {
		t.Fatalf("save: %v %v", saved, err)
	}
	created, err := deps.WorkspaceSave(ctx, "u1", "admin", ws.ID, "notes/todo.md", "- one\n", "absent")
	if err != nil || readLocal(t, dir, "notes/todo.md") != "- one\n" {
		t.Fatalf("create: %v %v", created, err)
	}
	changes, err := deps.AI.WorkspaceChanges(ctx, "u1", ws.ID, "", 10)
	if err != nil || len(changes) != 2 || !strings.HasPrefix(changes[0].RunID, "you-") {
		t.Fatalf("changes: %+v %v", changes, err)
	}
	// The file as it was before the change, for the diff.
	var edit ai.WorkspaceChange
	for _, change := range changes {
		if change.Path == "src/main.go" {
			edit = change
		}
	}
	original, err := deps.WorkspaceFile(ctx, "u1", "admin", ws.ID, "", edit.ID)
	if content, _ := jsonMap(original)["content"].(string); err != nil || content != "package main\n// edited elsewhere\n" {
		t.Fatalf("original: %v %v", original, err)
	}
	if _, err := deps.WorkspaceSave(ctx, "u1", "admin", ws.ID, "../escape.txt", "x", ""); err == nil {
		t.Fatal("a file outside the workspace was saved")
	}
	if _, err := deps.WorkspaceSave(ctx, "u1", "admin", ws.ID, ".server-panel/x", "x", ""); err == nil {
		t.Fatal("the panel folder was written")
	}
}

func must(value any, err error) any {
	if err != nil {
		panic(err)
	}
	return value
}

func TestStaticPreview(t *testing.T) {
	deps, ws, dir := editDeps(t)
	ctx := context.Background()
	_ = os.MkdirAll(filepath.Join(dir, "dist", "assets"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "dist", "index.html"), []byte("<h1>shop</h1>"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "dist", "assets", "app.js"), []byte("console.log(1)"), 0o644)
	started, err := deps.previewStart(ctx, wsCall(ws, map[string]any{"kind": "static"}))
	if err != nil {
		t.Fatal(err)
	}
	result := jsonMap(started)
	if field(result, "dir") != "dist" || !strings.HasPrefix(field(result, "url"), "/ai-preview/") {
		t.Fatalf("start: %+v", result)
	}
	preview, err := deps.ResolvePreview(ctx, field(result, "token"))
	if err != nil {
		t.Fatal(err)
	}
	// A path that climbs out is cleaned to one inside: no file there, so the
	// site's page, as for a client-side route.
	for rel, want := range map[string]string{"": "<h1>shop</h1>", "assets/app.js": "console.log(1)", "orders/42": "<h1>shop</h1>", "../../etc/passwd": "<h1>shop</h1>"} {
		data, _, err := deps.PreviewFile(ctx, preview, rel)
		if err != nil || string(data) != want {
			t.Fatalf("%q: %q %v", rel, data, err)
		}
	}
	for _, rel := range []string{"../src/main.go", "missing.js"} {
		if data, _, err := deps.PreviewFile(ctx, preview, rel); err == nil {
			t.Fatalf("%q was served: %q", rel, data)
		}
	}
	if _, err := deps.previewStop(ctx, wsCall(ws, nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := deps.ResolvePreview(ctx, preview.Token); !errors.Is(err, ai.ErrPreviewNotFound) {
		t.Fatalf("a stopped preview still resolves: %v", err)
	}
	if _, err := deps.previewStart(ctx, wsCall(ws, map[string]any{"kind": "static", "dir": "../.."})); err == nil {
		t.Fatal("a preview outside the workspace was started")
	}
}

func TestDevPreviewCommand(t *testing.T) {
	ws := ai.Workspace{Detected: map[string]any{"scripts": []any{"dev: vite", "build: vite build"}, "stack": map[string]any{"packageManager": "pnpm"}}}
	command, vite, err := devCommand(ws, "")
	if err != nil || command != "pnpm run dev" || !vite {
		t.Fatalf("default: %q %v %v", command, vite, err)
	}
	full := withBase(command, "/ai-preview/abc/", 5173, vite)
	if !strings.Contains(full, "pnpm run dev -- --host 127.0.0.1 --port 5173 --strictPort --base '/ai-preview/abc/'") || !strings.Contains(full, "BASE_PATH='/ai-preview/abc/'") {
		t.Fatalf("vite: %s", full)
	}
	plain := withBase("go run .", "/ai-preview/abc/", 8080, false)
	if !strings.HasPrefix(plain, "export HOST=127.0.0.1 PORT=8080") || strings.Contains(plain, "--base") {
		t.Fatalf("plain: %s", plain)
	}
	if _, _, err := devCommand(ai.Workspace{Detected: map[string]any{}}, ""); err == nil {
		t.Fatal("a workspace without a dev script got a command")
	}
	if _, _, err := devCommand(ws, "npm run dev\nrm -rf /"); err == nil {
		t.Fatal("a multi-line command was accepted")
	}
}
