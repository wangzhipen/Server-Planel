package aitools

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"

	_ "modernc.org/sqlite"
)

func TestWorkspaceRoots(t *testing.T) {
	for _, bad := range []string{"/", "/etc", "/etc/nginx", "/usr/local/src", "/home", "/srv", "/var/www", "/root", "/proc/1", "/var/lib/server-panel/x", "relative", ""} {
		if _, err := cleanWorkspaceRoot(bad); err == nil {
			t.Errorf("%q accepted as a workspace root", bad)
		}
	}
	for _, good := range []string{"/srv/apps/shop", "/home/dev/site", "/var/www/blog", "/opt/app", "/root/project"} {
		if got, err := cleanWorkspaceRoot(good + "/"); err != nil || got != good {
			t.Errorf("%q: %q %v", good, got, err)
		}
	}
	for raw, want := range map[string]string{"": "/srv/a", ".": "/srv/a", "src/x.go": "/srv/a/src/x.go", "/srv/a/b": "/srv/a/b", "src/../b": "/srv/a/b"} {
		if got, err := workspacePath("/srv/a", raw); err != nil || got != want {
			t.Errorf("path %q: %q %v", raw, got, err)
		}
	}
	for _, bad := range []string{"../b", "/srv/ab", "/etc/passwd", "src/../../x", "a\nb"} {
		if _, err := workspacePath("/srv/a", bad); err == nil {
			t.Errorf("path %q accepted", bad)
		}
	}
}

// Every workspace and server script parses and has no literal tab (an Agent
// shell would take it for completion).
func TestWorkspaceScriptsParse(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	scripts := []string{resolveScript("/srv/it's/app") + probeScript, resolveScript("/srv/shop") + workspaceProbeScript(true), appMapNginx, appMapPort}
	for _, script := range inspectScripts {
		scripts = append(scripts, script)
	}
	for _, script := range scripts {
		if strings.Contains(script, "\t") {
			t.Fatalf("literal tab in %q", script)
		}
		command := exec.Command(sh, "-n")
		command.Stdin = strings.NewReader(script)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s\n%s", err, output, script)
		}
	}
}

// workspaceDeps runs workspace scripts with the local sh in a temporary
// project, so the tools are tested against real find, grep, awk and git.
func workspaceDeps(t *testing.T) (*Deps, ai.Workspace, string) {
	t.Helper()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	dir := t.TempDir()
	files := map[string]string{
		"README.md":           "# Shop\nA small shop.\n",
		"package.json":        "{\n  \"name\": \"shop\",\n  \"scripts\": {\n    \"build\": \"vite build\",\n    \"test\": \"vitest run\"\n  }\n}\n",
		"src/main.go":         "package main\n\nfunc handleLogin() {}\n\ntype Server struct{}\n",
		"src/app.ts":          "export function startApp() {\n  handleLogin();\n}\nrouter.get('/api', list)\n",
		".env":                "DB_PASSWORD=hunter2secret\nPORT=3000\n",
		"node_modules/dep.js": "handleLogin()\n",
		"logo.png":            "\x89PNG\x00\x00\x00binary",
	}
	for name, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(name))
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var lines []string
	for i := 1; i <= 50; i++ {
		lines = append(lines, "line "+strings.Repeat("x", i%7))
	}
	_ = os.WriteFile(filepath.Join(dir, "long.txt"), []byte(strings.Join(lines, "\n")+"\n"), 0o644)
	output, err := exec.Command(sh, "-c", `cd "$1" && pwd -P`, "sh", filepath.ToSlash(dir)).Output()
	if err != nil {
		t.Skip("sh cannot enter the temporary directory")
	}
	root := strings.TrimSpace(string(output))
	if _, err := cleanWorkspaceRoot(root); err != nil {
		t.Skipf("temporary directory %s is not a usable root here", root)
	}
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if err := ai.EnsureExtensionSchema(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	service := ai.NewService(db, ai.Config{})
	service.SetExtensionsReady(true)
	deps := &Deps{AI: service}
	deps.workspaceHost = func(hostID string) error {
		if hostID != "h1" {
			return errors.New("host access denied")
		}
		return nil
	}
	deps.workspaceRun = func(ctx context.Context, hostID, script string) (hostexec.Result, error) {
		command := exec.CommandContext(ctx, sh, "-s")
		command.Stdin = strings.NewReader(script)
		out, err := command.CombinedOutput()
		code := 0
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			code, err = exitErr.ExitCode(), nil
		}
		return hostexec.Result{Output: string(out), ExitCode: code}, err
	}
	result, err := deps.wsOpen(context.Background(), ai.LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{"hostId": "h1", "root": root}})
	if err != nil {
		t.Fatalf("ws_open: %v", err)
	}
	ws := result.(map[string]any)["workspace"].(ai.Workspace)
	return deps, ws, dir
}

func wsCall(ws ai.Workspace, arguments map[string]any) ai.LocalCall {
	if arguments == nil {
		arguments = map[string]any{}
	}
	arguments["workspaceId"] = ws.ID
	return ai.LocalCall{UserID: "u1", Role: "admin", Arguments: arguments}
}

func TestWorkspaceOpenAndRead(t *testing.T) {
	deps, ws, _ := workspaceDeps(t)
	ctx := context.Background()
	if ws.Detected["size"] != nil || ws.Detected["files"] != nil {
		t.Fatal("ordinary ws_open must not walk the full tree")
	}
	extra, err := deps.wsOpen(ctx, ai.LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{"hostId": ws.HostID, "root": ws.Root, "inventory": true}})
	if err != nil {
		t.Fatal(err)
	}
	inventory := extra.(map[string]any)["workspace"].(ai.Workspace).Detected
	if inventory["size"] == nil || inventory["files"] == nil {
		t.Fatalf("explicit inventory missing: %v", inventory)
	}
	stack, _ := ws.Detected["stack"].(map[string]any)
	if ws.HostID != "h1" || stack["packageManager"] != "npm" || !strings.Contains(strings.Join(anyStrings(ws.Detected["scripts"]), ","), "build: vite build") {
		t.Fatalf("probe: %+v", ws.Detected)
	}
	// Another user does not see it; the last used one is the default.
	if _, err := deps.workspace(ctx, ai.LocalCall{UserID: "u2", Arguments: map[string]any{"workspaceId": ws.ID}}); !errors.Is(err, ai.ErrWorkspaceNotFound) {
		t.Fatalf("another user's workspace: %v", err)
	}
	if found, err := deps.workspace(ctx, ai.LocalCall{UserID: "u1", Arguments: map[string]any{}}); err != nil || found.ws.ID != ws.ID {
		t.Fatalf("default workspace: %v", err)
	}

	tree, err := deps.codeTree(ctx, wsCall(ws, nil))
	if err != nil {
		t.Fatal(err)
	}
	text := tree.(map[string]any)["tree"].(string)
	if !strings.Contains(text, "src/main.go") || strings.Contains(text, "node_modules") || strings.Contains(text, ".env") {
		t.Fatalf("tree:\n%s", text)
	}

	read, err := deps.codeRead(ctx, wsCall(ws, map[string]any{"path": "long.txt", "startLine": float64(10), "lines": float64(5)}))
	if err != nil {
		t.Fatal(err)
	}
	got := read.(map[string]any)
	if got["totalLines"] != 50 || got["endLine"] != 14 || !strings.Contains(got["content"].(string), "    10  line") || got["more"] == nil {
		t.Fatalf("read: %+v", got)
	}
	if _, err := deps.codeRead(ctx, wsCall(ws, map[string]any{"path": "logo.png"})); err == nil || !strings.Contains(err.Error(), "binary") {
		t.Fatalf("binary file read: %v", err)
	}
	if _, err := deps.codeRead(ctx, wsCall(ws, map[string]any{"path": "../outside.txt"})); err == nil {
		t.Fatal("a path outside the workspace was read")
	}
	env, err := deps.codeRead(ctx, wsCall(ws, map[string]any{"path": ".env"}))
	if err != nil || strings.Contains(env.(map[string]any)["content"].(string), "hunter2secret") {
		t.Fatalf(".env not masked: %v %v", env, err)
	}

	grep, err := deps.codeGrep(ctx, wsCall(ws, map[string]any{"pattern": "handleLogin"}))
	if err != nil {
		t.Fatal(err)
	}
	matches := grep.(map[string]any)["matches"].(string)
	if !strings.Contains(matches, "src/main.go:3:") || !strings.Contains(matches, "src/app.ts:2:") || strings.Contains(matches, "node_modules") {
		t.Fatalf("grep:\n%s", matches)
	}
	secret, _ := deps.codeGrep(ctx, wsCall(ws, map[string]any{"pattern": "PASSWORD"}))
	if strings.Contains(secret.(map[string]any)["matches"].(string), "hunter2secret") {
		t.Fatal("grep showed a password")
	}

	glob, err := deps.codeGlob(ctx, wsCall(ws, map[string]any{"pattern": "src/**/*.ts"}))
	if err != nil || strings.Join(glob.(map[string]any)["files"].([]string), ",") != "src/app.ts" {
		t.Fatalf("glob: %v %v", glob, err)
	}

	outline, err := deps.codeOutline(ctx, wsCall(ws, map[string]any{"path": "src"}))
	if err != nil {
		t.Fatal(err)
	}
	if text := outline.(map[string]any)["outline"].(string); !strings.Contains(text, "func handleLogin") || !strings.Contains(text, "export function startApp") || !strings.Contains(text, "router.get") {
		t.Fatalf("outline:\n%s", text)
	}

	def, err := deps.codeFindDef(ctx, wsCall(ws, map[string]any{"symbol": "handleLogin"}))
	if err != nil {
		t.Fatal(err)
	}
	defs := def.(map[string]any)["definitions"].([]string)
	if len(defs) != 1 || !strings.HasPrefix(defs[0], "src/main.go:3:") || len(def.(map[string]any)["references"].([]string)) != 2 {
		t.Fatalf("find_def: %+v", def)
	}

	summary, err := deps.wsSummary(ctx, wsCall(ws, nil))
	if err != nil {
		t.Fatal(err)
	}
	if s := summary.(map[string]any); !strings.Contains(s["readme"].(string), "A small shop") || len(s["languages"].([]map[string]any)) == 0 {
		t.Fatalf("summary: %+v", s)
	}

	if _, err := deps.gitStatus(ctx, wsCall(ws, nil)); err == nil || !strings.Contains(err.Error(), "git") {
		t.Fatalf("git_status outside a repository: %v", err)
	}
}

func TestWorkspaceGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	deps, ws, dir := workspaceDeps(t)
	ctx := context.Background()
	git := func(args ...string) {
		command := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		if output, err := command.CombinedOutput(); err != nil {
			t.Skipf("git %v: %v %s", args, err, output)
		}
	}
	git("init", "-q")
	git("add", "src", "README.md", "package.json")
	git("commit", "-q", "-m", "first commit")
	if err := os.WriteFile(filepath.Join(dir, "src", "main.go"), []byte("package main\n\nfunc handleLogin() { println(1) }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	status, err := deps.gitStatus(ctx, wsCall(ws, nil))
	if err != nil {
		t.Fatal(err)
	}
	files := status.(map[string]any)["files"].([]map[string]any)
	modified := false
	for _, file := range files {
		if file["path"] == "src/main.go" && file["status"] == "M" && file["added"] == "1" {
			modified = true
		}
	}
	if !modified {
		t.Fatalf("status: %+v", status)
	}
	diff, err := deps.codeDiff(ctx, wsCall(ws, map[string]any{"path": "src"}))
	if err != nil || !strings.Contains(diff.(map[string]any)["diff"].(string), "+func handleLogin() { println(1) }") {
		t.Fatalf("diff: %v %v", diff, err)
	}
	log, err := deps.gitLog(ctx, wsCall(ws, nil))
	if err != nil || len(log.(map[string]any)["commits"].([]string)) != 1 || !strings.Contains(log.(map[string]any)["commits"].([]string)[0], "first commit") {
		t.Fatalf("log: %v %v", log, err)
	}
	show, err := deps.gitShow(ctx, wsCall(ws, map[string]any{"rev": "HEAD", "path": "src/main.go"}))
	if err != nil || !strings.Contains(show.(map[string]any)["content"].(string), "func handleLogin() {}") {
		t.Fatalf("show: %v %v", show, err)
	}
	if _, err := deps.gitShow(ctx, wsCall(ws, map[string]any{"rev": "--output=/tmp/x"})); err == nil {
		t.Fatal("an option was accepted as a revision")
	}
	blame, err := deps.gitBlame(ctx, wsCall(ws, map[string]any{"path": "README.md"}))
	if err != nil || !strings.Contains(blame.(map[string]any)["blame"].(string), "# Shop") {
		t.Fatalf("blame: %v %v", blame, err)
	}
}

func TestServerAppMapParsing(t *testing.T) {
	blocks, upstreams := parseNginxBlocks("UP upstream shop_backend {\nUP server 127.0.0.1:3000;\nFILE /etc/nginx/conf.d/shop.conf\nserver_name shop.example.com;\nlisten 443 ssl;\nproxy_pass http://shop_backend;\n--\n")
	if len(blocks) != 1 || upstreams["shop_backend"][0] != 3000 {
		t.Fatalf("blocks=%v upstreams=%v", blocks, upstreams)
	}
	if match := upstreamName.FindStringSubmatch(blocks[0] + "\n"); match == nil || match[1] != "shop_backend" {
		t.Fatalf("upstream name: %v", match)
	}
	if match := proxiedPort.FindStringSubmatch("proxy_pass http://127.0.0.1:8080/;"); match == nil || match[1] != "8080" {
		t.Fatalf("proxied port: %v", match)
	}
	ports := parsePortMap("== PORT 3000\nPID 42\nUSER www\nCMD node server.js --token=abcdef123456\nCWD /srv/shop\nUNIT shop.service\nSYSTEMD ExecStart=/usr/bin/node server.js\nCODE /srv/shop\n== PORT 9\n")
	if len(ports) != 2 || ports[1]["note"] == nil {
		t.Fatalf("ports: %+v", ports)
	}
	process := ports[0]["processes"].([]map[string]any)[0]
	if process["workingDirectory"] != "/srv/shop" || process["systemdUnit"] != "shop.service" || process["gitRepository"] != "/srv/shop" {
		t.Fatalf("process: %+v", process)
	}
}

func anyStrings(value any) []string {
	switch typed := value.(type) {
	case []string:
		return typed
	case []any:
		out := []string{}
		for _, item := range typed {
			if text, ok := item.(string); ok {
				out = append(out, text)
			}
		}
		return out
	}
	return nil
}

// The workspace window shows refusals as written and hides host failures.
func TestForPerson(t *testing.T) {
	if _, err := forPerson(nil, errWorkspacePath); !errors.As(err, new(UserFacingError)) {
		t.Fatalf("refusal: %v", err)
	}
	// A host that cannot be reached: the person is told what to do, without
	// the transport's own text.
	if _, err := forPerson(nil, hostTransportError{errors.New("ssh detail")}); !errors.Is(err, errHostUnreachable) || strings.Contains(err.Error(), "ssh detail") {
		t.Fatalf("a host failure was shown to the person: %v", err)
	}
	if _, err := forPerson(nil, ai.ErrWorkspaceNotFound); !errors.Is(err, ai.ErrWorkspaceNotFound) || errors.As(err, new(UserFacingError)) {
		t.Fatalf("not found: %v", err)
	}
}
