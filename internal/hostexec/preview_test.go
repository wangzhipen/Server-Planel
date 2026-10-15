package hostexec

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreviewScriptShowsWhatWouldBeDeletedWithoutDeleting(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	dir := t.TempDir()
	for _, name := range []string{"a/one.log", "a/two.log", "a/keep.txt"} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root := filepath.ToSlash(dir)
	run := func(command string) string {
		script, ok := PreviewScript(command)
		if !ok {
			t.Fatalf("no preview for %q", command)
		}
		cmd := exec.Command("sh", "-c", script)
		cmd.Dir = os.TempDir()
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("preview failed: %v\n%s", err, out)
		}
		return string(out)
	}
	out := run("rm -rf " + root + "/a " + root + "/missing")
	if !strings.Contains(out, root+"/a") || !strings.Contains(out, "4 个文件/目录") || !strings.Contains(out, "不存在") {
		t.Fatalf("rm preview:\n%s", out)
	}
	out = run("find " + root + "/a -name '*.log' -delete")
	if !strings.Contains(out, "共 2 项") || !strings.Contains(out, "one.log") || strings.Contains(out, "keep.txt") {
		t.Fatalf("find preview:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "a", "one.log")); err != nil {
		t.Fatal("a preview must not delete anything")
	}
	for _, command := range []string{"systemctl restart nginx", "find / -name x -exec rm {} ;", "rm -rf $(cat list)"} {
		if _, ok := PreviewScript(command); ok {
			t.Fatalf("unexpected preview for %q", command)
		}
	}
}
