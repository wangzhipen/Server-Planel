package aitools

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtensionScriptReadsTheWorkspace(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	marker := newExtensionMarker()
	if strings.Contains(extensionScript(marker), "\t") {
		t.Fatal("no literal tabs in host scripts")
	}
	root := t.TempDir()
	write := func(rel, text string) {
		t.Helper()
		file := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".server-panel/skills/deploy/SKILL.md", "---\ndescription: 部署\n---\n步骤")
	write(".server-panel/skills/deploy/scripts/check.sh", "echo ok")
	write(".server-panel/skills/deploy/ref.md", "参考")
	write(".server-panel/skills/no-file/x.md", "x")
	write(".server-panel/commands/ship.md", "发布 $ARGUMENTS")
	write(".server-panel/commands/notes.txt", "not a command")
	write(".server-panel/mcp.json", `{"mcpServers": {}}`)
	rootPath := filepath.ToSlash(root)
	out, err := exec.Command("sh", "-c", "R='"+rootPath+"'\n"+extensionScript(marker)).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	files := parseExtensions(string(out), marker, "workspace", "w1")
	kinds := map[string]bool{}
	for _, file := range files {
		kinds[file.Kind+":"+file.Name] = true
		if file.Kind == "skill" {
			joined := strings.Join(file.Files, ",")
			if !strings.Contains(file.Text, "步骤") || !strings.Contains(joined, "scripts/check.sh") || !strings.Contains(joined, "ref.md") || strings.Contains(joined, "SKILL.md") {
				t.Fatalf("skill: %+v", file)
			}
		}
		if file.WorkspaceID != "w1" || file.Source != "workspace" {
			t.Fatalf("source: %+v", file)
		}
	}
	if len(files) != 3 || !kinds["skill:deploy"] || !kinds["command:ship.md"] || !kinds["mcp:mcp.json"] {
		t.Fatalf("files: %v", kinds)
	}
}

func TestIsExtensionFile(t *testing.T) {
	for rel, want := range map[string]bool{".server-panel/skills/a/SKILL.md": true, ".server-panel/commands/x.md": true, ".server-panel/mcp.json": true, "src/mcp.json": false, ".server-panel/PANEL.md": false} {
		if isExtensionFile(rel) != want {
			t.Fatalf("%s: want %v", rel, want)
		}
	}
}
