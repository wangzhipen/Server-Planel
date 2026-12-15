package aitools

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Diverged pulls, conflicts and the stash, run with real git: the editor
// used to stop at "pull failed" once the branches diverged, and had no way
// to resolve a conflict or stash changes (r535).
func TestGitEditorConflictsAndStash(t *testing.T) {
	for _, tool := range []string{"sh", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not installed")
		}
	}
	base := t.TempDir()
	sh := func(dir, script string) (string, error) {
		cmd := exec.Command("sh", "-c", script)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "HOME="+base)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	must := func(dir, script string) string {
		out, err := sh(dir, script)
		if err != nil {
			t.Fatalf("%s: %v\n%s", script, err, out)
		}
		return out
	}
	editor := func(dir, command string) string { return must(dir, gitInRepo+command) }

	must(base, "git init -q --bare -b main origin.git && git clone -q origin.git a 2>&1 && git clone -q origin.git b 2>&1")
	a, b := filepath.Join(base, "a"), filepath.Join(base, "b")
	for _, dir := range []string{a, b} {
		must(dir, "git config user.name tester && git config user.email t@example.com && git config core.autocrlf false && git checkout -q -b main 2>/dev/null || true")
	}
	must(a, "printf 'one\\ntwo\\nthree\\n' > f.txt && git add f.txt && git commit -qm base && git push -q origin main 2>&1")
	must(b, "git pull -q origin main 2>&1 && git branch -q --set-upstream-to=origin/main main")
	must(a, "printf 'one\\nTHEIRS\\nthree\\n' > f.txt && git commit -qam theirs && git push -q origin main 2>&1")
	must(b, "printf 'one\\nMINE\\nthree\\n' > f.txt && git commit -qam mine")

	pull := func(mode string) string {
		command, err := gitPullCommand(mode)
		if err != nil {
			t.Fatal(err)
		}
		return editor(b, command)
	}
	conflict := func(op, side, file string) string {
		command, err := gitConflictCommand(op, side, shQuote(file))
		if err != nil {
			t.Fatal(err)
		}
		return editor(b, command)
	}
	operation := func() string { return must(b, gitOperation) }

	if out := pull(""); !strings.Contains(out, "@@SP-DIVERGED") {
		t.Fatalf("a diverged pull is not reported:\n%s", out)
	}
	// Merge, stop on the conflict, abort.
	if out := pull("merge"); !strings.Contains(out, "@@SP-CONFLICT") || !strings.Contains(operation(), "@@SP-OP merge") {
		t.Fatalf("the merge conflict is not reported:\n%s", out)
	}
	conflict("abort", "", "")
	if op := operation(); strings.TrimSpace(op) != "" {
		t.Fatalf("abort left %q", op)
	}
	// Merge again, keep my side, mark resolved, continue.
	pull("merge")
	command, _ := gitConflictCommand("continue", "", "")
	if out, err := sh(b, gitInRepo+command); err == nil || !strings.Contains(out, "还有冲突") {
		t.Fatalf("continue with conflicts left should be refused: %v\n%s", err, out)
	}
	command, _ = gitConflictCommand("resolve", "", shQuote("f.txt"))
	if out, err := sh(b, gitInRepo+command); err == nil || !strings.Contains(out, "冲突标记") {
		t.Fatalf("a file with markers should not be marked resolved: %v\n%s", err, out)
	}
	conflict("take", "mine", "f.txt")
	conflict("continue", "", "")
	if data, _ := os.ReadFile(filepath.Join(b, "f.txt")); string(data) != "one\nMINE\nthree\n" || strings.TrimSpace(operation()) != "" {
		t.Fatalf("after keeping mine: %q, operation %q", data, operation())
	}
	// A rebase conflict: "mine" is still the local commit.
	must(a, "git pull -q origin main 2>&1 && printf 'one\\nA2\\nthree\\n' > f.txt && git commit -qam a2 && git push -q origin main 2>&1")
	must(b, "printf 'one\\nB2\\nthree\\n' > f.txt && git commit -qam b2")
	if out := pull("rebase"); !strings.Contains(out, "@@SP-CONFLICT") || !strings.Contains(operation(), "@@SP-OP rebase") {
		t.Fatalf("the rebase conflict is not reported:\n%s", out)
	}
	conflict("take", "mine", "f.txt")
	conflict("continue", "", "")
	if data, _ := os.ReadFile(filepath.Join(b, "f.txt")); string(data) != "one\nB2\nthree\n" {
		t.Fatalf("rebase kept %q", data)
	}

	// Stash: save, list, pop.
	stash := func(op, message, ref string) string {
		command, err := gitStashCommand(op, message, ref)
		if err != nil {
			t.Fatal(err)
		}
		return editor(b, command)
	}
	command, _ = gitStashCommand("stash-save", "", "")
	if out, err := sh(b, gitInRepo+command); err == nil || !strings.Contains(out, "没有可以暂存的改动") {
		t.Fatalf("an empty stash should be refused: %v\n%s", err, out)
	}
	must(b, "printf 'wip\\n' >> f.txt && printf 'new\\n' > new.txt")
	stash("stash-save", "half done", "")
	if status := must(b, "git status --porcelain"); strings.TrimSpace(status) != "" {
		t.Fatalf("the stash left changes:\n%s", status)
	}
	stashes := parseGitStashes(stash("stash-list", "", ""))
	if len(stashes) != 1 || stashes[0].Ref != "stash@{0}" || !strings.Contains(stashes[0].Message, "half done") {
		t.Fatalf("stashes: %+v", stashes)
	}
	stash("stash-pop", "", "stash@{0}")
	if data, _ := os.ReadFile(filepath.Join(b, "new.txt")); string(data) != "new\n" {
		t.Fatalf("pop did not bring back the new file: %q", data)
	}
	if _, err := gitStashCommand("stash-drop", "", "stash@{0}; rm -rf /"); err == nil {
		t.Fatal("a made-up stash name must be refused")
	}
}

func TestNoWindowsGitIsRecognised(t *testing.T) {
	if !noWindowsGit(errors.New("这一步要用 Git for Windows（…）需要时从 git-scm.com 安装后重试 / this step needs Git for Windows")) {
		t.Fatal("the client's no-Git answer was not recognised")
	}
	if noWindowsGit(errors.New("workspace root is missing")) {
		t.Fatal("an unrelated error was taken for missing Git")
	}
}
