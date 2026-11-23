package aitools

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/gitforge"
)

// gitRepo turns the test workspace into a repository with one commit.
func gitRepo(t *testing.T, dir string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"config", "user.email", "dev@example.com"},
		{"config", "user.name", "Dev"},
		{"add", "-A"},
		{"commit", "-q", "-m", "start"},
	} {
		command := exec.Command("git", args...)
		command.Dir = dir
		if out, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = dir
	out, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestWorktreeMakeMergeAndDiscard(t *testing.T) {
	deps, ws, dir := workspaceDeps(t)
	gitRepo(t, dir)
	ctx := context.Background()
	if err := deps.AI.SetWorkspaceWritable(ctx, "u1", ws.ID, true); err != nil {
		t.Fatal(err)
	}

	made, err := deps.wsWorktree(ctx, wsCall(ws, map[string]any{"task": "Add Cart Page"}))
	if err != nil {
		t.Fatalf("ws_worktree: %v", err)
	}
	result := made.(map[string]any)
	treeID := result["workspaceId"].(string)
	if result["branch"] != "sp/add-cart-page" || result["parentId"] != ws.ID {
		t.Fatalf("made: %+v", result)
	}
	tree, err := deps.AI.Workspace(ctx, "u1", treeID)
	if err != nil || !tree.Writable || tree.ParentID != ws.ID || !strings.HasSuffix(tree.Root, "/.server-panel/worktrees/add-cart-page") {
		t.Fatalf("stored worktree: %+v %v", tree, err)
	}
	treeDir := filepath.Join(dir, ".server-panel", "worktrees", "add-cart-page")
	if branch := gitOut(t, treeDir, "rev-parse", "--abbrev-ref", "HEAD"); branch != "sp/add-cart-page" {
		t.Fatalf("worktree branch: %s", branch)
	}
	// The panel's folder stays out of the parent's status.
	if status := gitOut(t, dir, "status", "--porcelain"); status != "" {
		t.Fatalf("parent status after making a worktree:\n%s", status)
	}
	// Asking again for the same task gives the same worktree.
	again, err := deps.wsWorktree(ctx, wsCall(ws, map[string]any{"task": "add-cart-page"}))
	if err != nil || again.(map[string]any)["workspaceId"] != treeID {
		t.Fatalf("same task again: %v %v", again, err)
	}
	// Worktrees are not made from worktrees.
	if _, err := deps.wsWorktree(ctx, wsCall(tree, map[string]any{"task": "nested"})); err == nil {
		t.Fatal("a worktree of a worktree was made")
	}

	// Work in the worktree, uncommitted; the parent does not change.
	if err := os.WriteFile(filepath.Join(treeDir, "cart.txt"), []byte("cart\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	listed, err := deps.wsWorktreeList(ctx, wsCall(ws, nil))
	if err != nil {
		t.Fatal(err)
	}
	items := listed.(map[string]any)["worktrees"].([]map[string]any)
	if len(items) != 1 || items[0]["uncommitted"] != 1 || items[0]["ahead"] != 0 {
		t.Fatalf("list: %+v", items)
	}
	if _, err := os.Stat(filepath.Join(dir, "cart.txt")); !os.IsNotExist(err) {
		t.Fatal("the worktree's file reached the parent before merging")
	}

	merged, err := deps.wsWorktreeMerge(ctx, wsCall(tree, map[string]any{"message": "Add the cart"}))
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	out := merged.(map[string]any)
	if out["merged"] != true || out["removed"] != true || out["commits"] != 1 {
		t.Fatalf("merge result: %+v", out)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "cart.txt")); err != nil || strings.TrimSpace(string(data)) != "cart" {
		t.Fatalf("merged file: %q %v", data, err)
	}
	if _, err := os.Stat(treeDir); !os.IsNotExist(err) {
		t.Fatal("the worktree folder is still there")
	}
	if branches := gitOut(t, dir, "branch", "--list", "sp/*"); branches != "" {
		t.Fatalf("branch left behind: %s", branches)
	}
	if _, err := deps.AI.Workspace(ctx, "u1", treeID); !errors.Is(err, ai.ErrWorkspaceNotFound) {
		t.Fatalf("worktree record left behind: %v", err)
	}

	// A conflict is aborted and reported; the parent is untouched.
	second, err := deps.wsWorktree(ctx, wsCall(ws, map[string]any{"task": "readme"}))
	if err != nil {
		t.Fatal(err)
	}
	secondID := second.(map[string]any)["workspaceId"].(string)
	secondDir := filepath.Join(dir, ".server-panel", "worktrees", "readme")
	_ = os.WriteFile(filepath.Join(secondDir, "README.md"), []byte("# From the worktree\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("# From the parent\n"), 0o644)
	gitOut(t, dir, "commit", "-q", "-am", "parent change")
	secondTree, _ := deps.AI.Workspace(ctx, "u1", secondID)
	conflicted, err := deps.wsWorktreeMerge(ctx, wsCall(secondTree, nil))
	if err != nil {
		t.Fatalf("conflicting merge: %v", err)
	}
	if files, _ := conflicted.(map[string]any)["conflicts"].([]string); len(files) != 1 || files[0] != "README.md" {
		t.Fatalf("conflicts: %+v", conflicted)
	}
	if status := gitOut(t, dir, "status", "--porcelain"); status != "" {
		t.Fatalf("the parent was left mid-merge:\n%s", status)
	}
	if verdict := worktreeMergeVerified(ctx, ai.LocalCall{}, conflicted); verdict.OK {
		t.Fatal("a conflict verified as done")
	}

	// Discarding removes the folder, the unmerged branch and the record.
	if _, err := deps.wsWorktreeDiscard(ctx, wsCall(secondTree, nil)); err != nil {
		t.Fatalf("discard: %v", err)
	}
	if _, err := os.Stat(secondDir); !os.IsNotExist(err) {
		t.Fatal("discarded folder is still there")
	}
	if branches := gitOut(t, dir, "branch", "--list", "sp/*"); branches != "" {
		t.Fatalf("discarded branch left behind: %s", branches)
	}
}

func TestWorktreeTaskNames(t *testing.T) {
	cases := map[string]string{"Add Cart Page": "add-cart-page", "  fix: login/bug #12 ": "fix-login-bug-12", "修复登录": "", "a--b": "a-b"}
	for input, want := range cases {
		if got := ai.WorktreeTask(input); got != want {
			t.Fatalf("%q: %q, want %q", input, got, want)
		}
	}
	if got := ai.WorktreeTask(strings.Repeat("abc ", 30)); len(got) > 40 || strings.HasSuffix(got, "-") {
		t.Fatalf("long name: %q", got)
	}
	parent := ai.Workspace{Backend: ai.WorkspaceOnClient, Root: `D:\code\shop`}
	if root := ai.WorktreeRoot(parent, "x"); root != `D:\code\shop\.server-panel\worktrees\x` {
		t.Fatalf("client root: %s", root)
	}
}

func TestGitPRAndReview(t *testing.T) {
	deps, ws, dir := workspaceDeps(t)
	gitRepo(t, dir)
	ctx := context.Background()
	gitOut(t, dir, "remote", "add", "origin", "https://github.com/acme/shop.git")
	gitOut(t, dir, "switch", "-q", "-c", "feature")
	var created string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /user":
			_, _ = w.Write([]byte(`{"login":"octo"}`))
		case "GET /repos/acme/shop":
			_, _ = w.Write([]byte(`{"default_branch":"main"}`))
		case "POST /repos/acme/shop/pulls":
			created = "yes"
			_, _ = w.Write([]byte(`{"number":5,"state":"open","html_url":"https://github.com/acme/shop/pull/5","head":{"ref":"feature"},"base":{"ref":"main"}}`))
		case "GET /repos/acme/shop/pulls/5":
			_, _ = w.Write([]byte(`{"number":5,"title":"Feature","state":"open","head":{"ref":"feature"},"base":{"ref":"main"}}`))
		case "GET /repos/acme/shop/pulls/5/files":
			_, _ = w.Write([]byte(`[{"filename":"a.go","status":"modified","patch":"` + strings.Repeat("x", 20000) + `"}]`))
		case "GET /repos/acme/shop/pulls/5/comments", "GET /repos/acme/shop/issues/5/comments":
			_, _ = w.Write([]byte(`[]`))
		case "POST /repos/acme/shop/issues/5/comments":
			_, _ = w.Write([]byte(`{"html_url":"https://github.com/acme/shop/pull/5#c"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	deps.gitForgeBase = server.URL

	// Without a token the tools say where to add one.
	if _, err := deps.gitPR(ctx, wsCall(ws, map[string]any{"title": "Feature", "push": false})); !errors.Is(err, ai.ErrGitTokenMissing) {
		t.Fatalf("no token: %v", err)
	}
	box, err := ai.NewSecretBox("MDEyMzQ1Njc4OTAxMjM0NTY3ODkwMTIzNDU2Nzg5MDE=")
	if err != nil {
		t.Fatal(err)
	}
	deps.AI.SetGitTokenBox(box)
	view, err := deps.SaveGitToken(ctx, "u1", "github", "ghp_abcdefgh1234")
	if err != nil || view.Login != "octo" || view.Hint != "••••1234" {
		t.Fatalf("save token: %+v %v", view, err)
	}

	pr, err := deps.gitPR(ctx, wsCall(ws, map[string]any{"title": "Feature", "push": false}))
	if err != nil {
		t.Fatalf("git_pr: %v", err)
	}
	if out := pr.(map[string]any); out["number"] != 5 || out["base"] != "main" || out["head"] != "feature" || created == "" {
		t.Fatalf("pr: %+v", out)
	}
	review, err := deps.prReview(ctx, wsCall(ws, map[string]any{"number": float64(5)}))
	if err != nil {
		t.Fatalf("pr_review: %v", err)
	}
	files, _ := review.(map[string]any)["files"].([]gitforge.PRFile)
	if len(files) != 1 || len(files[0].Patch) > prPatchLimit+200 || !strings.Contains(files[0].Patch, "只保留了开头") {
		t.Fatalf("review files: %+v", files)
	}
	if posted, err := deps.prComment(ctx, ai.LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{"url": "https://github.com/acme/shop/pull/5", "body": "Looks good"}}); err != nil || posted.(map[string]any)["posted"] != true {
		t.Fatalf("pr_comment: %v %v", posted, err)
	}
	// Another person has no token.
	if _, err := deps.prComment(ctx, ai.LocalCall{UserID: "u2", Arguments: map[string]any{"url": "https://github.com/acme/shop/pull/5", "body": "x"}}); !errors.Is(err, ai.ErrGitTokenMissing) {
		t.Fatalf("another user's token: %v", err)
	}
	// The PR head cannot be the base.
	gitOut(t, dir, "switch", "-q", "main")
	if _, err := deps.gitPR(ctx, wsCall(ws, map[string]any{"title": "x", "push": false})); err == nil || !strings.Contains(err.Error(), "main") {
		t.Fatalf("head equals base: %v", err)
	}
}
