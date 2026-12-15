package aitools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
)

// TestIDEBrowse lists a host folder to pick a project from (found by Joan,
// r518: opening a host project meant typing a path blind).
func TestIDEBrowse(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("browses a Linux host's folders (/etc, /proc, absolute Linux paths); runs on Linux CI")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"shop/.git", "blog", "notes", ".cache", "my site"} {
		_ = os.MkdirAll(filepath.Join(root, dir), 0o755)
	}
	_ = os.WriteFile(filepath.Join(root, "shop", "package.json"), []byte("{}"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "blog", "wp-config.php"), []byte("<?php"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "README.md"), []byte("hi"), 0o644)
	_ = os.Symlink(filepath.Join(root, "blog"), filepath.Join(root, "blog-link"))
	deps := &Deps{
		workspaceHost: func(string) error { return nil },
		workspaceRun: func(ctx context.Context, _, script string) (hostexec.Result, error) {
			// A script's own exit code is in the result, not a transport error.
			out, _ := exec.CommandContext(ctx, "sh", "-c", script).CombinedOutput()
			return hostexec.Result{Output: string(out)}, nil
		},
	}
	listed, err := deps.IDEBrowse(context.Background(), "u1", "admin", "h1", root)
	if err != nil {
		t.Fatalf("browse: %v", err)
	}
	result := listed.(map[string]any)
	dirs := map[string]ideBrowseEntry{}
	for _, entry := range result["dirs"].([]ideBrowseEntry) {
		dirs[entry.Name] = entry
	}
	if got := strings.Join(dirs["shop"].Markers, ","); got != ".git,package.json" || !dirs["shop"].Open || dirs["shop"].Path != root+"/shop" {
		t.Fatalf("shop = %+v", dirs["shop"])
	}
	if !dirs[".cache"].Hidden || len(dirs["notes"].Markers) != 0 || dirs["my site"].Path != root+"/my site" || strings.Join(dirs["blog-link"].Markers, ",") != "wp-config.php" {
		t.Fatalf("dirs = %+v", dirs)
	}
	if files := toJSON(result["files"]); !strings.Contains(files, "README.md") || result["path"] != root || result["parent"] != filepath.Dir(root) {
		t.Fatalf("result = %s", toJSON(result))
	}
	inside, err := deps.IDEBrowse(context.Background(), "u1", "admin", "h1", root+"/shop")
	if err != nil || inside.(map[string]any)["open"] != true || toJSON(inside.(map[string]any)["markers"]) != `[".git","package.json"]` {
		t.Fatalf("inside = %s, %v", toJSON(inside), err)
	}
	// The top of the tree: browsable, the guarded folders not openable, the
	// system ones not even browsable.
	top, err := deps.IDEBrowse(context.Background(), "u1", "admin", "h1", "/")
	if err != nil {
		t.Fatalf("browse /: %v", err)
	}
	for _, entry := range top.(map[string]any)["dirs"].([]ideBrowseEntry) {
		switch entry.Name {
		case "etc", "proc":
			if entry.Enter || entry.Open {
				t.Fatalf("%s = %+v", entry.Name, entry)
			}
		case "tmp", "home":
			if !entry.Enter || entry.Open || entry.Reason == "" {
				t.Fatalf("%s = %+v", entry.Name, entry)
			}
		}
	}
	if _, err := deps.IDEBrowse(context.Background(), "u1", "admin", "h1", "/etc/nginx"); err == nil {
		t.Fatal("browsed into /etc")
	}
	if _, err := deps.IDEBrowse(context.Background(), "u1", "admin", "h1", root+"/gone"); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("missing = %v", err)
	}
	suggested, err := deps.IDEBrowse(context.Background(), "u1", "admin", "h1", "")
	if err != nil || suggested.(map[string]any)["places"] == nil {
		t.Fatalf("suggestions = %v, %v", suggested, err)
	}
}
