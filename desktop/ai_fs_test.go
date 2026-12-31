package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fsCall(t *testing.T, root string, args fsArgs) map[string]any {
	t.Helper()
	result, err := runFS(context.Background(), root, args)
	if err != nil {
		t.Fatalf("%s %s: %v", args.Action, args.Path, err)
	}
	encoded, _ := json.Marshal(result)
	out := map[string]any{}
	_ = json.Unmarshal(encoded, &out)
	return out
}

// TestWorkspaceFS covers the native file operations the code editor uses on
// this computer without Git for Windows.
func TestWorkspaceFS(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(filepath.Join(root, "src", "deep"), 0o755)
	_ = os.MkdirAll(filepath.Join(root, "node_modules", "x"), 0o755)
	_ = os.MkdirAll(filepath.Join(root, ".git", "info"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"scripts":{"dev":"vite","build":"vite build"}}`), 0o644)
	_ = os.WriteFile(filepath.Join(root, "src", "main.go"), []byte("package main\n\nfunc handleLogin() {}\n// login done\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "src", "deep", "a.txt"), []byte("deep login\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "server.key"), []byte("login secret\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "node_modules", "x", "i.js"), []byte("login\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, ".env"), []byte("A=1\n"), 0o644)

	probe := fsCall(t, root, fsArgs{Action: "probe"})["output"].(string)
	for _, want := range []string{"ROOT " + root, "GIT", "FILE package.json", `PKG "build": "vite build",`, "COUNT 5"} {
		if !strings.Contains(probe, want) {
			t.Fatalf("probe lacks %q:\n%s", want, probe)
		}
	}
	// The panel can open a folder without recursively counting its files.
	quick := fsCall(t, root, fsArgs{Action: "probe", QuickProbe: true})["output"].(string)
	if !strings.Contains(quick, "FILE package.json") || !strings.Contains(quick, "PKG") || strings.Contains(quick, "COUNT ") || strings.Contains(quick, "SIZE ") {
		t.Fatalf("unexpected quick probe: %s", quick)
	}

	tree := fsCall(t, root, fsArgs{Action: "tree", Depth: 1, Hidden: true, Skip: []string{".git", ".server-panel"}})["output"].(string)
	if !strings.Contains(tree, "d 0 src") || !strings.Contains(tree, "d 0 node_modules") || !strings.Contains(tree, "f 4 .env") || strings.Contains(tree, ".git") || strings.Contains(tree, "main.go") {
		t.Fatalf("tree depth 1:\n%s", tree)
	}
	deep := fsCall(t, root, fsArgs{Action: "tree", Path: "src", Depth: 3, Skip: []string{"node_modules"}})["output"].(string)
	if deep != "d 0 deep\nf 11 deep/a.txt\nf 50 main.go" {
		t.Fatalf("tree of src:\n%s", deep)
	}
	if _, err := runFS(context.Background(), root, fsArgs{Action: "tree", Path: "src/main.go"}); err == nil {
		t.Fatal("tree of a file")
	}
	if _, err := runFS(context.Background(), root, fsArgs{Action: "read", Path: "../outside"}); err == nil {
		t.Fatal("read outside the folder")
	}

	read := fsCall(t, root, fsArgs{Action: "read", Path: "src/main.go", WithData: true})
	data, _ := base64.StdEncoding.DecodeString(read["data"].(string))
	if read["kind"] != "file" || !strings.Contains(string(data), "handleLogin") || read["lines"].(float64) != 4 || read["real"] != "src/main.go" {
		t.Fatalf("read = %v", read)
	}
	piece := fsCall(t, root, fsArgs{Action: "read", Path: "src/main.go", WithData: true, Offset: 14, Length: 4})
	if got, _ := base64.StdEncoding.DecodeString(piece["data"].(string)); string(got) != "func" || piece["size"].(float64) != 50 {
		t.Fatalf("piece = %v", piece)
	}
	if kind := fsCall(t, root, fsArgs{Action: "read", Path: "nope.txt"})["kind"]; kind != "missing" {
		t.Fatalf("missing = %v", kind)
	}
	if kind := fsCall(t, root, fsArgs{Action: "read", Path: "src"})["kind"]; kind != "dir" {
		t.Fatalf("dir = %v", kind)
	}

	// A save checks the content it expects, creates folders, and refuses a
	// stale one.
	changed := fsCall(t, root, fsArgs{Action: "write", Path: "src/main.go", Data: base64.StdEncoding.EncodeToString([]byte("x")), Expected: "stale"})
	if changed["changed"] != true {
		t.Fatalf("stale write = %v", changed)
	}
	written := fsCall(t, root, fsArgs{Action: "write", Path: "web/新页面.html", Data: base64.StdEncoding.EncodeToString([]byte("<h1>你好</h1>\n")), Expected: "absent"})
	if written["written"] != true {
		t.Fatalf("write = %v", written)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "web", "新页面.html")); string(got) != "<h1>你好</h1>\n" {
		t.Fatalf("written = %q", got)
	}

	// Snapshots: kept once, and a delete moves the file into it.
	if state := fsCall(t, root, fsArgs{Action: "snapshot", Path: "src/main.go", Snap: ".server-panel/snapshots/run1/src/main.go"})["state"]; state != "SAVED" {
		t.Fatalf("snapshot = %v", state)
	}
	if state := fsCall(t, root, fsArgs{Action: "snapshot", Path: "src/main.go", Snap: ".server-panel/snapshots/run1/src/main.go"})["state"]; state != "KEPT" {
		t.Fatalf("second snapshot = %v", state)
	}
	if state := fsCall(t, root, fsArgs{Action: "snapshot", Path: "new.txt", Snap: ".server-panel/snapshots/run1/new.txt"})["state"]; state != "ABSENT" {
		t.Fatalf("absent snapshot = %v", state)
	}
	if exclude, _ := os.ReadFile(filepath.Join(root, ".git", "info", "exclude")); !strings.Contains(string(exclude), ".server-panel/") {
		t.Fatalf("exclude = %q", exclude)
	}
	if _, err := runFS(context.Background(), root, fsArgs{Action: "snapshot", Path: "src/main.go", Snap: "elsewhere/main.go"}); err == nil {
		t.Fatal("snapshot outside the panel folder")
	}
	if state := fsCall(t, root, fsArgs{Action: "snapshot", Path: "src/deep", Snap: ".server-panel/snapshots/run2/src/deep", Move: true})["state"]; state != "SAVED" {
		t.Fatalf("delete snapshot = %v", state)
	}
	if _, err := os.Stat(filepath.Join(root, "src", "deep")); !os.IsNotExist(err) {
		t.Fatal("the deleted folder is still there")
	}
	if state := fsCall(t, root, fsArgs{Action: "restore", Path: "src/deep", Snap: ".server-panel/snapshots/run2/src/deep", Trash: ".server-panel/trash/r1"})["state"]; state != "RESTORED" {
		t.Fatalf("restore = %v", state)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "src", "deep", "a.txt")); string(got) != "deep login\n" {
		t.Fatalf("restored = %q", got)
	}
	_ = os.WriteFile(filepath.Join(root, "src", "main.go"), []byte("changed by hand\n"), 0o644)
	if state := fsCall(t, root, fsArgs{Action: "restore", Path: "src/main.go", Snap: ".server-panel/snapshots/run1/src/main.go", Expected: "other", Trash: ".server-panel/trash/r1"})["state"]; state != "CHANGED" {
		t.Fatalf("restore over a later change = %v", state)
	}
	if state := fsCall(t, root, fsArgs{Action: "restore", Path: "src/main.go", Snap: ".server-panel/snapshots/run1/src/main.go", Trash: ".server-panel/trash/r1"})["state"]; state != "RESTORED" {
		t.Fatalf("forced restore = %v", state)
	}
	if got, _ := os.ReadFile(filepath.Join(root, ".server-panel", "trash", "r1", "src", "main.go")); string(got) != "changed by hand\n" {
		t.Fatalf("trash = %q", got)
	}

	// Folders and moves.
	fsCall(t, root, fsArgs{Action: "mkdir", Path: "lib/util"})
	if _, err := runFS(context.Background(), root, fsArgs{Action: "mkdir", Path: "lib"}); err != errFSExists {
		t.Fatalf("mkdir over an existing folder = %v", err)
	}
	fsCall(t, root, fsArgs{Action: "move", Path: "web/新页面.html", To: "lib/page.html"})
	if _, err := os.Stat(filepath.Join(root, "lib", "page.html")); err != nil {
		t.Fatal(err)
	}
	if _, err := runFS(context.Background(), root, fsArgs{Action: "move", Path: "src/main.go", To: "package.json"}); err != errFSTarget {
		t.Fatalf("move over a file = %v", err)
	}

	// Search: dependency folders and key files are left out.
	grep := fsCall(t, root, fsArgs{Action: "grep", Pattern: "LOGIN", IgnoreCase: true, Skip: []string{"node_modules", ".git", ".server-panel"}, Secret: []string{"*.key"}})["output"].(string)
	if grep != "src/deep/a.txt:1:deep login\nsrc/main.go:3:func handleLogin() {}\nsrc/main.go:4:// login done" {
		t.Fatalf("grep:\n%s", grep)
	}
	regex := fsCall(t, root, fsArgs{Action: "grep", Pattern: `func \w+Login`, Regex: true, Path: "src", Context: 1})["output"].(string)
	if regex != "src/main.go-2-\nsrc/main.go:3:func handleLogin() {}\nsrc/main.go-4-// login done" {
		t.Fatalf("grep with context:\n%s", regex)
	}
	files := fsCall(t, root, fsArgs{Action: "grep", Pattern: "login", FilesOnly: true, Glob: "*.txt", Skip: []string{".server-panel"}})["output"].(string)
	if files != "src/deep/a.txt" {
		t.Fatalf("files only:\n%s", files)
	}
}
