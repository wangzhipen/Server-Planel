package aitools

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A folder download packs the project without what is rebuilt or fetched
// again, nor the panel's own folder (r535).
func TestDownloadPackLeavesOutBuildFolders(t *testing.T) {
	for _, tool := range []string{"sh", "tar"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not installed")
		}
	}
	dir := t.TempDir()
	for _, file := range []string{"src/app.js", "node_modules/x/index.js", ".git/HEAD", wsPanelDir + "/tmp/a", "web/node_modules/y.js", "README.md"} {
		full := filepath.Join(dir, "p", filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("sh", "-c", "tar -czf pack.tar.gz -C p "+packExcludes+" . && tar -tzf pack.tar.gz")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	list := string(out)
	for _, want := range []string{"src/app.js", "README.md"} {
		if !strings.Contains(list, want) {
			t.Fatalf("%s missing:\n%s", want, list)
		}
	}
	for _, unwanted := range []string{"node_modules", ".git/", wsPanelDir} {
		if strings.Contains(list, unwanted) {
			t.Fatalf("%s packed:\n%s", unwanted, list)
		}
	}
}
