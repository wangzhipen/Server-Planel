package gitdeploy

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type memoryStore struct {
	mu   sync.Mutex
	data map[string]string
}

func (m *memoryStore) Get(_ context.Context, key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value, ok := m.data[key]
	return value, ok, nil
}

func (m *memoryStore) SetMany(_ context.Context, values map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key, value := range values {
		m.data[key] = value
	}
	return nil
}

func newService(run Runner) *Service {
	return &Service{
		Store:  &memoryStore{data: map[string]string{}},
		Run:    run,
		Sealer: Sealer{Seal: func(v string) (string, error) { return "sealed:" + v, nil }, Open: func(v string) (string, error) { return strings.TrimPrefix(v, "sealed:"), nil }},
	}
}

func validApp() App {
	return App{Name: "web", HostID: "h1", Repo: "https://example.com/team/web.git", Deploy: "echo ok"}
}

func TestNormalize(t *testing.T) {
	app, err := normalize(validApp())
	if err != nil || app.Branch != "main" || app.Dir != "/opt/apps/web" || app.Keep != 5 || app.HealthSeconds != 60 {
		t.Fatalf("app = %+v, %v", app, err)
	}
	bad := []func(*App){
		func(a *App) { a.Name = "Web" },
		func(a *App) { a.Repo = "file:///etc" },
		func(a *App) { a.Repo = "https://x.com/a b" },
		func(a *App) { a.Branch = "a..b" },
		func(a *App) { a.Dir = "/opt" },
		func(a *App) { a.Dir = "/opt/../etc" },
		func(a *App) { a.Dir = "relative/dir" },
		func(a *App) { a.Deploy = "" },
		func(a *App) { a.HealthURL = "http://x/'; rm -rf /" },
	}
	for index, change := range bad {
		app := validApp()
		change(&app)
		if _, err := normalize(app); !errors.Is(err, ErrInvalid) {
			t.Fatalf("case %d accepted: %+v", index, app)
		}
	}
	for _, repo := range []string{"git@github.com:team/web.git", "ssh://git@gitee.com:22/team/web.git", "http://10.0.0.5:3000/team/web"} {
		app := validApp()
		app.Repo = repo
		if _, err := normalize(app); err != nil {
			t.Fatalf("%s: %v", repo, err)
		}
	}
}

func TestEnvVersions(t *testing.T) {
	ctx := context.Background()
	service := newService(nil)
	app, secret, err := service.Create(ctx, "u1", validApp())
	if err != nil || secret == "" || app.SealedSecret == secret {
		t.Fatalf("create: %v", err)
	}
	if _, _, err := service.Create(ctx, "u1", validApp()); err == nil {
		t.Fatal("duplicate name accepted")
	}
	if v, err := service.SaveEnv(ctx, app.ID, "u1", "", []EnvInput{{Key: "PORT", Value: "8080"}, {Key: "DB_PASSWORD", Value: "s3cret!"}}); err != nil || v != 1 {
		t.Fatalf("save 1: %d %v", v, err)
	}
	if _, err := service.SaveEnv(ctx, app.ID, "u1", "", []EnvInput{{Key: "NEW_TOKEN", Keep: true}}); err == nil {
		t.Fatal("kept a missing key")
	}
	if _, err := service.SaveEnv(ctx, app.ID, "u1", "", []EnvInput{{Key: "A", Value: "x\ny"}}); err == nil {
		t.Fatal("newline accepted")
	}
	if v, err := service.SaveEnv(ctx, app.ID, "u2", "port", []EnvInput{{Key: "PORT", Value: "9090"}, {Key: "DB_PASSWORD", Value: masked, Keep: true}, {Key: "MODE", Value: "prod"}}); err != nil || v != 2 {
		t.Fatalf("save 2: %d %v", v, err)
	}
	app, _ = service.Get(ctx, app.ID)
	vars, version, _ := service.CurrentEnv(app)
	if version != 2 || len(vars) != 3 || vars[1].Value != "s3cret!" {
		t.Fatalf("current = %d %+v", version, vars)
	}
	views, _ := service.Versions(app)
	if len(views) != 2 || views[0].Version != 2 || strings.Join(views[0].Changed, ",") != "PORT" || strings.Join(views[0].Added, ",") != "MODE" || views[0].Vars[1].Value != masked {
		t.Fatalf("views = %+v", views)
	}
	if v, err := service.RestoreEnv(ctx, app.ID, "u1", 1); err != nil || v != 3 {
		t.Fatalf("restore: %d %v", v, err)
	}
	app, _ = service.Get(ctx, app.ID)
	vars, _, _ = service.CurrentEnv(app)
	if len(vars) != 2 || vars[0].Value != "8080" {
		t.Fatalf("restored = %+v", vars)
	}
}

func TestReadResult(t *testing.T) {
	var run Run
	readResult(&run, "  echo \"__RELEASE__ $N\"\n==> git clone\n__COMMIT__ abc123 fix: login page\n==> deploy\n__RELEASE__ 20261108101010\n")
	if run.Status != "success" || run.Release != "20261108101010" || run.Commit != "abc123" || run.Message != "fix: login page" {
		t.Fatalf("success = %+v", run)
	}
	run = Run{}
	readResult(&run, "__COMMIT__ def456 x\n==> failed, rolling back\n__ROLLEDBACK__ 20261108101010 20261108111111\n")
	if run.Status != "rolled_back" || run.RolledTo != "20261108101010" || run.Release != "20261108111111" {
		t.Fatalf("rollback = %+v", run)
	}
	run = Run{}
	readResult(&run, "__FAILED__ 构建失败，没有切换版本\n")
	if run.Status != "failed" || run.Error != "构建失败，没有切换版本" {
		t.Fatalf("failed = %+v", run)
	}
}

func TestRedact(t *testing.T) {
	vars := []EnvVar{{Key: "API_TOKEN", Value: "tok-123456"}, {Key: "PORT", Value: "808080"}}
	out := redact("+ ENVB64='QUJD'\nusing tok-123456 on 808080\n", "QUJD", vars)
	if strings.Contains(out, "QUJD") || strings.Contains(out, "tok-123456") || !strings.Contains(out, "808080") {
		t.Fatalf("out = %q", out)
	}
}

func TestVerify(t *testing.T) {
	secret, body := "s3cret", []byte(`{"ref":"refs/heads/main"}`)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	sum := hex.EncodeToString(mac.Sum(nil))
	stamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	gitee := hmac.New(sha256.New, []byte(secret))
	gitee.Write([]byte(stamp + "\n" + secret))
	staleStamp := "1700000000000"
	staleGitee := hmac.New(sha256.New, []byte(secret))
	staleGitee.Write([]byte(staleStamp + "\n" + secret))
	cases := []struct {
		headers map[string]string
		query   string
		ok      bool
	}{
		{map[string]string{"X-Hub-Signature-256": "sha256=" + sum}, "", true},
		{map[string]string{"X-Hub-Signature-256": "sha256=00"}, "", false},
		{map[string]string{"X-Gitea-Signature": sum}, "", true},
		{map[string]string{"X-Gitlab-Token": secret}, "", true},
		{map[string]string{"X-Gitlab-Token": "nope"}, "", false},
		{map[string]string{"X-Gitee-Token": secret}, "", true},
		{map[string]string{"X-Gitee-Token": base64.StdEncoding.EncodeToString(gitee.Sum(nil)), "X-Gitee-Timestamp": stamp}, "", true},
		{map[string]string{"X-Gitee-Token": base64.StdEncoding.EncodeToString(staleGitee.Sum(nil)), "X-Gitee-Timestamp": staleStamp}, "", false},
		// A token in the URL would be written to access logs.
		{nil, secret, false},
		{nil, "", false},
	}
	for index, item := range cases {
		header := func(name string) string { return item.headers[name] }
		query := func(string) string { return item.query }
		if verify(secret, header, query, body) != item.ok {
			t.Fatalf("case %d: want %v", index, item.ok)
		}
	}
}

func TestWebhookFilters(t *testing.T) {
	ctx := context.Background()
	started := make(chan string, 4)
	service := newService(func(_ context.Context, _ hosts.User, _ string, _ string, _ time.Duration) (string, int, error) {
		started <- "run"
		return "__RELEASE__ 20261108101010\n", 0, nil
	})
	app, secret, _ := service.Create(ctx, "u1", validApp())
	header := func(values map[string]string) func(string) string {
		return func(name string) string { return values[name] }
	}
	none := func(string) string { return "" }
	if _, ok, err := service.Webhook(ctx, app.ID, header(map[string]string{"X-Gitlab-Token": "bad"}), none, nil); ok || !errors.Is(err, ErrDenied) {
		t.Fatalf("bad token: %v %v", ok, err)
	}
	if _, ok, err := service.Webhook(ctx, app.ID, header(map[string]string{"X-Gitlab-Token": secret, "X-GitHub-Event": "ping"}), none, []byte(`{}`)); ok || err != nil {
		t.Fatalf("ping: %v %v", ok, err)
	}
	if _, ok, err := service.Webhook(ctx, app.ID, header(map[string]string{"X-Gitlab-Token": secret}), none, []byte(`{"ref":"refs/heads/dev"}`)); ok || err != nil {
		t.Fatalf("other branch: %v %v", ok, err)
	}
	run, ok, err := service.Webhook(ctx, app.ID, header(map[string]string{"X-Gitlab-Token": secret, "X-Gitlab-Event": "Push Hook"}), none, []byte(`{"ref":"refs/heads/main"}`))
	if !ok || err != nil || run.Trigger != "webhook" {
		t.Fatalf("push: %+v %v %v", run, ok, err)
	}
	<-started
	waitFinished(t, service, app.ID)
	runs, _ := service.Runs(ctx, app.ID)
	if len(runs) != 1 || runs[0].Status != "success" {
		t.Fatalf("runs = %+v", runs)
	}
}

func waitFinished(t *testing.T, service *Service, appID string) {
	t.Helper()
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		service.mu.Lock()
		busy := service.running[appID]
		service.mu.Unlock()
		if !busy {
			return
		}
	}
	t.Fatal("run did not finish")
}

func TestParseReleases(t *testing.T) {
	got := parseReleases("  [ \"$d\" = \"$C\" ] && echo \"__REL__ $d * $h\"\n__REL__ 20261108111111 * abc\n__REL__ 20261108101010 - def\n__REL__ ../x - \n__DONE__\n")
	if len(got) != 2 || !got[0].Current || got[1].Commit != "def" {
		t.Fatalf("got = %+v", got)
	}
}

// TestDeployScript runs the real script with the local shell and git: a
// first deploy, a second deploy whose command fails and rolls back, and a
// rollback to a chosen release.
func TestDeployScript(t *testing.T) {
	sh, errSh := exec.LookPath("sh")
	_, errGit := exec.LookPath("git")
	if errSh != nil || errGit != nil {
		t.Skip("needs sh and git")
	}
	if exec.Command(sh, "-c", `d=$(mktemp -d) && ln -s "$d" "$d.l" && [ -L "$d.l" ]; r=$?; rm -rf "$d" "$d.l"; exit $r`).Run() != nil {
		t.Skip("this shell has no real symbolic links")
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
	write := func(content string) {
		if err := os.WriteFile(filepath.Join(repo, "app.txt"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("v1")
	gitRun("add", ".")
	gitRun("commit", "-q", "-m", "first")
	target := filepath.Join(root, "site")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	app := App{Name: "site", Repo: shellPath(repo), Branch: "main", Dir: shellPath(target), Build: `cat app.txt > built.txt`, Deploy: `test "$(cat app.txt)" != broken && echo "deployed $(cat built.txt) port=$PORT"`, HealthSeconds: 5, Keep: 5}
	envB64 := base64.StdEncoding.EncodeToString([]byte(envFile([]EnvVar{{Key: "PORT", Value: "8080"}})))
	runScript := func(release string) Run {
		out, err := exec.Command(sh, "-c", deployScript(app, envB64, release)).CombinedOutput()
		if err != nil {
			t.Fatalf("script: %v %s", err, out)
		}
		var run Run
		readResult(&run, string(out))
		return run
	}
	first := runScript("")
	if first.Status != "success" || first.Message != "first" || !strings.Contains(first.Log, "deployed v1 port=8080") {
		t.Fatalf("first = %+v", first)
	}
	time.Sleep(1100 * time.Millisecond) // release names are per second
	write("broken")
	gitRun("commit", "-q", "-am", "second")
	second := runScript("")
	if second.Status != "rolled_back" || second.RolledTo != first.Release {
		t.Fatalf("second = %+v", second)
	}
	current, _ := os.ReadFile(filepath.Join(target, "current", "app.txt"))
	if strings.TrimSpace(string(current)) != "v1" {
		t.Fatalf("current = %q", current)
	}
	again := runScript(first.Release)
	if again.Status != "success" || again.Release != first.Release {
		t.Fatalf("rollback = %+v", again)
	}
	if missing := runScript("20000101000000"); missing.Status != "failed" {
		t.Fatalf("missing = %+v", missing)
	}
}
