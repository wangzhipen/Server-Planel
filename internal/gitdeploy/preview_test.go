package gitdeploy

import (
	"context"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func previewApp() App {
	app := validApp()
	app.Previews, app.PreviewDeploy, app.PreviewStop, app.PreviewURL = true, "./start.sh", "./stop.sh", "http://203.0.113.10:{port}/?pr={pr}"
	return app
}

func TestNormalizePreview(t *testing.T) {
	app, err := normalize(previewApp())
	if err != nil || app.PreviewPort != defaultPortBase {
		t.Fatalf("app = %+v, %v", app, err)
	}
	off := validApp()
	off.PreviewDeploy = ""
	if _, err := normalize(off); err != nil {
		t.Fatalf("previews off: %v", err)
	}
	for _, change := range []func(*App){
		func(app *App) { app.PreviewDeploy = "" },
		func(app *App) { app.PreviewPort = 80 },
		func(app *App) { app.PreviewPort = 65530 },
		func(app *App) { app.PreviewURL = "ftp://x" },
		func(app *App) { app.PreviewStop = strings.Repeat("x", 2001) },
	} {
		app := previewApp()
		change(&app)
		if _, err := normalize(app); err == nil {
			t.Errorf("%+v was accepted", app)
		}
	}
	if got := previewURL(app, 7, 20003); got != "http://203.0.113.10:20003/?pr=7" {
		t.Fatalf("url = %q", got)
	}
}

func TestParsePullRequest(t *testing.T) {
	cases := []struct {
		name string
		body string
		want pullRequest
	}{
		{"github opened", `{"action":"opened","number":12,"pull_request":{"title":"Add x","head":{"ref":"feature/x","repo":{"full_name":"team/web"}},"base":{"ref":"main","repo":{"full_name":"team/web"}}}}`,
			pullRequest{Number: 12, Title: "Add x", Branch: "feature/x", Base: "main", SameRepo: true, Open: true}},
		{"github fork", `{"action":"synchronize","number":13,"pull_request":{"head":{"ref":"main","repo":{"full_name":"stranger/web"}},"base":{"ref":"main","repo":{"full_name":"team/web"}}}}`,
			pullRequest{Number: 13, Branch: "main", Base: "main", Open: true}},
		{"github closed", `{"action":"closed","number":12,"pull_request":{"number":12,"head":{"ref":"feature/x","repo":{"full_name":"team/web"}},"base":{"ref":"main","repo":{"full_name":"team/web"}}}}`,
			pullRequest{Number: 12, Branch: "feature/x", Base: "main", SameRepo: true, Closed: true}},
		{"gitea synchronized", `{"action":"synchronized","number":4,"pull_request":{"number":4,"head":{"ref":"dev","repo":{"full_name":"Team/Web"}},"base":{"ref":"main","repo":{"full_name":"team/web"}}}}`,
			pullRequest{Number: 4, Branch: "dev", Base: "main", SameRepo: true, Open: true}},
		{"gitlab merge", `{"object_kind":"merge_request","object_attributes":{"iid":9,"action":"merge","title":"T","source_branch":"dev","target_branch":"main","source_project_id":5,"target_project_id":5}}`,
			pullRequest{Number: 9, Title: "T", Branch: "dev", Base: "main", SameRepo: true, Closed: true}},
		{"gitlab fork", `{"object_attributes":{"iid":10,"action":"open","source_branch":"dev","target_branch":"main","source_project_id":6,"target_project_id":5}}`,
			pullRequest{Number: 10, Branch: "dev", Base: "main", Open: true}},
		{"gitlab title edit", `{"object_attributes":{"iid":10,"action":"approved","source_branch":"dev","target_branch":"main","source_project_id":5,"target_project_id":5}}`,
			pullRequest{Number: 10, Branch: "dev", Base: "main", SameRepo: true}},
	}
	for _, item := range cases {
		got, ok := parsePullRequest([]byte(item.body))
		if !ok || got != item.want {
			t.Errorf("%s: %+v %v", item.name, got, ok)
		}
	}
	if _, ok := parsePullRequest([]byte(`{"ref":"refs/heads/main"}`)); ok {
		t.Error("a push was read as a pull request")
	}
}

func waitKey(t *testing.T, service *Service, key string) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		service.mu.Lock()
		busy := service.running[key]
		service.mu.Unlock()
		if !busy {
			return
		}
	}
	t.Fatal("preview work did not finish")
}

func TestPreviewWebhook(t *testing.T) {
	ctx := context.Background()
	scripts := make(chan string, 8)
	service := newService(func(_ context.Context, _ hosts.User, _ string, script string, _ time.Duration) (string, int, error) {
		scripts <- script
		if strings.Contains(script, "__PREVIEW__") {
			return "__COMMIT__ abc123 Add x\n__PREVIEW__ ok\n", 0, nil
		}
		return "__REMOVED__\n", 0, nil
	})
	finished := 0
	service.PreviewFinished = func(context.Context, App, Preview) { finished++ }
	app, secret, err := service.Create(ctx, "u1", previewApp())
	if err != nil {
		t.Fatal(err)
	}
	header := func(event string) func(string) string {
		return func(name string) string {
			return map[string]string{"X-Gitlab-Token": secret, "X-GitHub-Event": event}[name]
		}
	}
	none := func(string) string { return "" }
	event := func(action string, number int, head, base, from string) []byte {
		return []byte(`{"action":"` + action + `","number":` + strconv.Itoa(number) + `,"pull_request":{"title":"PR","head":{"ref":"` + head + `","repo":{"full_name":"` + from + `"}},"base":{"ref":"` + base + `","repo":{"full_name":"team/web"}}}}`)
	}
	for name, body := range map[string][]byte{
		"fork":         event("opened", 3, "evil", "main", "stranger/web"),
		"other branch": event("opened", 3, "x", "release", "team/web"),
		"label":        event("labeled", 3, "x", "main", "team/web"),
	} {
		if _, ok, err := service.Webhook(ctx, app.ID, header("pull_request"), none, body); ok || err != nil {
			t.Fatalf("%s: started=%v %v", name, ok, err)
		}
	}
	if _, ok, err := service.Webhook(ctx, app.ID, header("pull_request"), none, event("opened", 3, "feature/x", "main", "team/web")); !ok || err != nil {
		t.Fatalf("opened: %v %v", ok, err)
	}
	if script := <-scripts; !strings.Contains(script, "/opt/apps/web/previews/pr-3") || !strings.Contains(script, "'feature/x'") || !strings.Contains(script, "./start.sh") {
		t.Fatalf("script = %s", script)
	}
	waitKey(t, service, previewKey(app.ID, 3))
	if _, err := service.StartPreview(ctx, app.ID, 8, "dev", "", "manual", hosts.User{ID: "u1", Role: "admin"}, "joan"); err != nil {
		t.Fatal(err)
	}
	<-scripts
	waitKey(t, service, previewKey(app.ID, 8))
	previews, _ := service.Previews(ctx, app.ID)
	if len(previews) != 2 || previews[0].PR != 8 || previews[0].Port != defaultPortBase+1 || previews[1].Port != defaultPortBase || previews[1].Status != "ready" || previews[1].Commit != "abc123" || previews[1].URL != "http://203.0.113.10:20000/?pr=3" {
		t.Fatalf("previews = %+v", previews)
	}
	// A new push keeps the port.
	if _, ok, _ := service.Webhook(ctx, app.ID, header("pull_request"), none, event("synchronize", 3, "feature/x", "main", "team/web")); !ok {
		t.Fatal("synchronize did not deploy")
	}
	<-scripts
	waitKey(t, service, previewKey(app.ID, 3))
	if _, ok, err := service.Webhook(ctx, app.ID, header("pull_request"), none, event("closed", 3, "feature/x", "main", "team/web")); !ok || err != nil {
		t.Fatalf("closed: %v %v", ok, err)
	}
	if script := <-scripts; !strings.Contains(script, "./stop.sh") || !strings.Contains(script, "__REMOVED__") {
		t.Fatalf("remove script = %s", script)
	}
	waitKey(t, service, previewKey(app.ID, 3))
	previews, _ = service.Previews(ctx, app.ID)
	if len(previews) != 1 || previews[0].PR != 8 || previews[0].Port != defaultPortBase+1 {
		t.Fatalf("after close = %+v", previews)
	}
	if _, ok, err := service.Webhook(ctx, app.ID, header("pull_request"), none, event("closed", 3, "feature/x", "main", "team/web")); ok || err != nil {
		t.Fatalf("closing again: %v %v", ok, err)
	}
	if finished != 4 {
		t.Fatalf("finished = %d", finished)
	}
	off := previewApp()
	off.Name, off.Previews = "api", false
	other, _, _ := service.Create(ctx, "u1", off)
	if _, err := service.StartPreview(ctx, other.ID, 1, "dev", "", "manual", hosts.User{ID: "u1"}, "joan"); err == nil {
		t.Fatal("a preview started with previews off")
	}
}

func TestFreePort(t *testing.T) {
	app := App{PreviewPort: 30000}
	previews := []Preview{}
	for pr := 1; pr <= maxPreviews; pr++ {
		port := freePort(app, previews, pr)
		if port != 30000+pr-1 {
			t.Fatalf("pr %d got %d", pr, port)
		}
		previews = append(previews, Preview{PR: pr, Port: port})
	}
	if freePort(app, previews, 99) != 0 {
		t.Fatal("more previews than allowed")
	}
	if freePort(app, previews, 4) != 30003 {
		t.Fatal("a pull request lost its port")
	}
}

func TestPreviewScript(t *testing.T) {
	sh, errSh := exec.LookPath("sh")
	_, errGit := exec.LookPath("git")
	if errSh != nil || errGit != nil {
		t.Skip("needs sh and git")
	}
	shellPath := func(path string) string {
		out, err := exec.Command(sh, "-c", `cd "$1" && pwd`, "_", path).Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	gitRun := func(args ...string) {
		command := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "app.txt"), []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun("add", ".")
	gitRun("commit", "-q", "-m", "first")
	gitRun("checkout", "-q", "-b", "feature/x")
	if err := os.WriteFile(filepath.Join(repo, "app.txt"), []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun("commit", "-q", "-am", "second")
	target := filepath.Join(root, "site")
	stops := filepath.Join(root, "stops")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	app := App{Repo: shellPath(repo), Dir: shellPath(target), Build: `cp app.txt built.txt`,
		PreviewDeploy: `echo "started $(cat built.txt) on $PORT for #$PREVIEW_PR $PREVIEW_BRANCH"`,
		PreviewStop:   `echo "stop $PREVIEW_PR" >> ` + shellQuote(shellPath(root)+"/stops")}
	env := base64.StdEncoding.EncodeToString([]byte(envFile([]EnvVar{{Key: "PORT", Value: "20004"}, {Key: "PREVIEW_PR", Value: "7"}, {Key: "PREVIEW_BRANCH", Value: "feature/x"}})))
	run := func(script string) string {
		out, err := exec.Command(sh, "-c", script).CombinedOutput()
		if err != nil {
			t.Fatalf("script: %v %s\n%s", err, out, script)
		}
		return string(out)
	}
	var preview Preview
	readPreview(&preview, run(previewScript(app, 7, "feature/x", env)))
	if preview.Status != "ready" || preview.Message != "second" || !strings.Contains(preview.Log, "started v2 on 20004 for #7 feature/x") {
		t.Fatalf("first = %+v", preview)
	}
	readPreview(&preview, run(previewScript(app, 7, "feature/x", env)))
	if preview.Status != "ready" {
		t.Fatalf("again = %+v", preview)
	}
	if data, _ := os.ReadFile(stops); string(data) != "stop 7\n" {
		t.Fatalf("stops after redeploy = %q", data)
	}
	var failed Preview
	readPreview(&failed, run(previewScript(app, 8, "missing", env)))
	if failed.Status != "failed" || failed.Error != "拉取 PR 分支失败" {
		t.Fatalf("missing branch = %+v", failed)
	}
	if out := run(removeScript(app, 7)); !strings.Contains(out, "__REMOVED__") {
		t.Fatalf("remove: %s", out)
	}
	if data, _ := os.ReadFile(stops); string(data) != "stop 7\nstop 7\n" {
		t.Fatalf("stops after remove = %q", data)
	}
	if _, err := os.Stat(filepath.Join(target, "previews", "pr-7")); !os.IsNotExist(err) {
		t.Fatalf("preview directory left: %v", err)
	}
	if out := run(removeScript(app, 7)); !strings.Contains(out, "__REMOVED__") {
		t.Fatalf("removing a gone preview: %s", out)
	}
}
