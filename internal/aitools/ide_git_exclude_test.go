package aitools

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A repository made after the panel's folder exists must not list (and so
// commit) .server-panel; running the step twice adds it once.
func TestGitExcludePanel(t *testing.T) {
	for _, tool := range []string{"sh", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not installed")
		}
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, wsPanelDir, "term"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, wsPanelDir, "term", "out"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app.py"), []byte("print(1)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(script string) string {
		cmd := exec.Command("sh", "-c", script)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", script, err, out)
		}
		return string(out)
	}
	run("git init -q && " + gitExcludePanel + " && " + gitExcludePanel)
	status := run("git status --porcelain --untracked-files=all")
	if strings.Contains(status, wsPanelDir) || !strings.Contains(status, "app.py") {
		t.Fatalf("status lists:\n%s", status)
	}
	exclude, err := os.ReadFile(filepath.Join(dir, ".git", "info", "exclude"))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(exclude), wsPanelDir+"/"); n != 1 {
		t.Fatalf("exclude holds %d entries:\n%s", n, exclude)
	}
}
