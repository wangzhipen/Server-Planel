package aitools

import "testing"

func TestParseGitStatusKeepsTheWorkspacesFiles(t *testing.T) {
	output := "__SIZE 10\n M app/main.go\n?? app/new.txt\nR  app/b.go\napp/a.go\nA  other/x.go\nUU app/c.go\n M app/.server-panel/x\n" +
		"@@SP-PREFIX app/\n@@SP-BRANCH main\n@@SP-HEAD abc123\n@@SP-TRACK 2\t3\n@@SP-UPSTREAM origin/main\n@@SP-NAME yes\n"
	out := parseGitStatus(output, false)
	files := out["files"].([]GitFile)
	if len(files) != 4 {
		t.Fatalf("files %+v", files)
	}
	want := map[string]string{"main.go": "modified", "new.txt": "untracked", "b.go": "renamed", "c.go": "conflict"}
	for _, file := range files {
		if want[file.Path] != file.Status {
			t.Errorf("%s: %s", file.Path, file.Status)
		}
	}
	if out["branch"] != "main" || out["behind"] != 2 || out["ahead"] != 3 || out["identity"] != true || out["upstream"] != "origin/main" {
		t.Fatalf("header %+v", out)
	}
	if parseGitStatus("@@SP-NOREPO\n", false)["repo"] != false || parseGitStatus("@@SP-NOGIT\n", false)["git"] != false {
		t.Fatal("no repository")
	}
}

func TestGitEditorPathsStayInTheWorkspace(t *testing.T) {
	if _, err := gitEditorPaths("/srv/app", []string{"../etc/passwd"}); err == nil {
		t.Fatal("outside the workspace")
	}
	if _, err := gitEditorPaths("/srv/app", []string{".server-panel/snap"}); err == nil {
		t.Fatal("the panel's folder")
	}
	paths, err := gitEditorPaths("/srv/app", []string{"src/a.go", "./b.go"})
	if err != nil || len(paths) != 2 || paths[0] != "src/a.go" || paths[1] != "b.go" {
		t.Fatalf("%v %v", paths, err)
	}
}
