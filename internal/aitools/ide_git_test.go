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

func TestParseGitLogAndShow(t *testing.T) {
	commits := parseGitLog("noise\n@@SP-C abc1234\x1fAda\x1f2 hours ago\x1f2026-12-07T10:00:00+08:00\x1ffix: a | b\r\n@@SP-C short\x1fonly\n")
	if len(commits) != 1 || commits[0].Hash != "abc1234" || commits[0].Author != "Ada" || commits[0].Subject != "fix: a | b" || commits[0].When != "2 hours ago" {
		t.Fatalf("%+v", commits)
	}
	message, files := parseGitShow("fix it\n\nbody\n@@SP-FILES\nM\tapp.py\nR100\told.py\tnew.py\n\n")
	if message != "fix it\n\nbody" || len(files) != 2 || files[1]["status"] != "R" || files[1]["path"] != "new.py" {
		t.Fatalf("%q %+v", message, files)
	}
	if gitHash.MatchString("abc; rm -rf /") || !gitHash.MatchString("abc1234") {
		t.Fatal("hash check")
	}
}
