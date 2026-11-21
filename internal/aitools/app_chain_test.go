package aitools

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
)

func TestServiceSpec(t *testing.T) {
	w := workspaceCall{ws: ai.Workspace{ID: "w1", Root: "/srv/apps/shop", Owner: "deploy"}}
	bad := []map[string]any{
		{"name": "Shop", "command": "node server.js"},
		{"name": "shop", "command": "node a.js\nrm -rf /"},
		{"name": "shop", "command": "node a.js", "user": "root"},
		{"name": "shop", "command": "node a.js", "cwd": "../other"},
		{"name": "shop", "command": "node a.js", "cwd": ".server-panel/x"},
		{"name": "shop", "command": "node a.js", "env": map[string]any{"BAD-KEY": "1"}},
		{"name": "shop", "command": "node a.js", "env": map[string]any{"K": "a\nb"}},
		{"name": "shop", "command": "node a.js", "restart": "never"},
	}
	for _, arguments := range bad {
		if _, err := serviceSpecFrom(w, arguments); err == nil {
			t.Errorf("accepted %v", arguments)
		}
	}
	spec, err := serviceSpecFrom(w, map[string]any{"name": "shop-api", "command": "node server.js", "cwd": "api", "port": float64(3000), "env": map[string]any{"DB": `a"b\c`}})
	if err != nil {
		t.Fatal(err)
	}
	if spec.user != "deploy" || spec.cwd != "/srv/apps/shop/api" || spec.env["PORT"] != "3000" {
		t.Fatalf("spec: %+v", spec)
	}
	env := spec.envFile()
	if !strings.Contains(env, `DB="a\"b\\c"`) || !strings.Contains(env, `PORT="3000"`) || !strings.HasPrefix(env, managedMark) {
		t.Fatalf("env file:\n%s", env)
	}
	unit := spec.unit("/srv/apps/shop")
	for _, want := range []string{managedMark, "User=deploy", "WorkingDirectory=/srv/apps/shop/api", "EnvironmentFile=/etc/sp-app/shop-api.env", "ExecStart=/bin/sh /etc/sp-app/shop-api.sh", "Restart=on-failure", "WantedBy=multi-user.target"} {
		if !strings.Contains(unit, want) {
			t.Fatalf("unit lacks %q:\n%s", want, unit)
		}
	}
	if launcher := spec.launcher(); !strings.Contains(launcher, "cd '/srv/apps/shop/api' || exit 1") || !strings.Contains(launcher, "exec /bin/sh -lc 'exec node server.js'") {
		t.Fatalf("launcher:\n%s", launcher)
	}
	if strings.Contains(unit+env+spec.launcher(), "\t") {
		t.Fatal("a tab in a host script hangs the Agent's shell")
	}
}

func TestServiceSetupReportsWhatRuns(t *testing.T) {
	deps, ws, _ := editDeps(t)
	local := deps.workspaceRun
	staged := map[string]string{}
	write := deps.workspaceWrite
	deps.workspaceWrite = func(file string, data []byte) error {
		staged[file[strings.LastIndex(file, "/")+1:]] = string(data)
		return write(file, data)
	}
	answer := "ACTIVE active\nLISTEN yes\n__LOG\nstarted"
	deps.workspaceRun = func(ctx context.Context, hostID, script string) (hostexec.Result, error) {
		if strings.Contains(script, "systemctl") {
			if strings.Contains(script, "\t") {
				t.Error("tab in a host script")
			}
			return hostexec.Result{Output: answer}, nil
		}
		return local(ctx, hostID, script)
	}
	ctx := ai.WithRequestID(context.Background(), "run1")
	out, err := deps.serviceSetup(ctx, wsCall(ws, map[string]any{"name": "shop-api", "command": "node server.js", "port": float64(3000), "env": map[string]any{"TOKEN": "s3cret"}}))
	if err != nil {
		t.Fatal(err)
	}
	result := jsonMap(out)
	if result["verified"] != true || result["unit"] != "sp-app-shop-api.service" || result["logs"] != nil {
		t.Fatalf("result: %v", result)
	}
	if !strings.Contains(staged["env"], `TOKEN="s3cret"`) || !strings.Contains(staged["unit"], "ExecStart=") || staged["run.sh"] == "" {
		t.Fatalf("staged: %v", staged)
	}
	if strings.Contains(field(result, "envFile"), "s3cret") {
		t.Fatal("a secret came back in the result")
	}
	answer = "ACTIVE failed\nLISTEN no\n__LOG\nError: Cannot find module 'express'"
	out, err = deps.serviceSetup(ctx, wsCall(ws, map[string]any{"name": "shop-api", "command": "node server.js", "port": float64(3000)}))
	if err != nil {
		t.Fatal(err)
	}
	result = jsonMap(out)
	if result["verified"] != false || !strings.Contains(field(result, "logs"), "Cannot find module") {
		t.Fatalf("failed result: %v", result)
	}
	if undo := undoServiceSetup(wsCall(ws, nil), out); undo.Tool != "service_remove" || undo.Arguments["name"] != "shop-api" {
		t.Fatalf("undo: %+v", undo)
	}
}

func TestDeployHelpers(t *testing.T) {
	if got, err := upstreamURL("3000"); err != nil || got != "http://127.0.0.1:3000" {
		t.Fatalf("port: %q %v", got, err)
	}
	if got, err := upstreamURL("http://127.0.0.1:8000/"); err != nil || got != "http://127.0.0.1:8000" {
		t.Fatalf("url: %q %v", got, err)
	}
	for _, bad := range []string{"99999", "ftp://x", "localhost"} {
		if _, err := upstreamURL(bad); err == nil {
			t.Errorf("upstream %q accepted", bad)
		}
	}
	if target, err := deployTarget(map[string]any{"name": "shop"}); err != nil || target != "/var/www/shop" {
		t.Fatalf("target: %q %v", target, err)
	}
	for _, bad := range []map[string]any{{}, {"target": "/etc/nginx"}, {"target": "/var/www/a b"}, {"name": "../x"}} {
		if _, err := deployTarget(bad); err == nil {
			t.Errorf("target %v accepted", bad)
		}
	}
	compose := ai.Workspace{Detected: map[string]any{"markers": []any{"package.json", "docker-compose.yml"}}}
	if deployMode(compose, map[string]any{}) != "compose" || deployMode(compose, map[string]any{"mode": "static"}) != "static" || deployMode(ai.Workspace{}, map[string]any{}) != "" {
		t.Fatal("deploy mode")
	}
	if script := (&Deps{}).healthScript(map[string]any{"domain": "shop.example", "healthUrl": "/api/health"}); !strings.Contains(script, "Host: shop.example") || !strings.Contains(script, "http://127.0.0.1:80/api/health") {
		t.Fatalf("health: %s", script)
	}
	if (&Deps{}).healthScript(map[string]any{}) != "" {
		t.Fatal("a check without anywhere to check")
	}
	call := ai.LocalCall{Arguments: map[string]any{"workspaceId": "w1"}}
	if undo := undoWsDeploy(call, map[string]any{"mode": "static", "target": "/var/www/shop", "release": "b", "replaced": "a"}); undo.Tool != "ws_deploy" || undo.Arguments["rollback"] != true {
		t.Fatalf("undo static: %+v", undo)
	}
	if undo := undoWsDeploy(call, map[string]any{"mode": "static", "target": "/var/www/shop", "release": "a", "replaced": ""}); undo.Tool != "" || undo.Reason == "" {
		t.Fatalf("undo first release: %+v", undo)
	}
	if undo := undoWsDeploy(call, map[string]any{"mode": "service"}); undo.Tool != "" {
		t.Fatalf("undo service: %+v", undo)
	}
}

func TestDeployAsksOncePerTarget(t *testing.T) {
	deps, ws, _ := editDeps(t)
	ctx := context.Background()
	arguments := map[string]any{"mode": "static", "name": "shop"}
	if !deps.askForDeploy(ctx, wsCall(ws, arguments)) {
		t.Fatal("the first deployment did not ask")
	}
	if err := deps.AI.TrustWorkspaceCommand(ctx, "u1", ws.ID, deployKey(ws, arguments)); err != nil {
		t.Fatal(err)
	}
	if deps.askForDeploy(ctx, wsCall(ws, arguments)) {
		t.Fatal("the same deployment asked again")
	}
	if !deps.askForDeploy(ctx, wsCall(ws, map[string]any{"mode": "static", "name": "other"})) {
		t.Fatal("another target did not ask")
	}
}

func TestWorkspaceCreate(t *testing.T) {
	deps, ws, _ := editDeps(t)
	local := deps.workspaceRun
	var created string
	deps.workspaceRun = func(ctx context.Context, hostID, script string) (hostexec.Result, error) {
		if strings.Contains(script, "mkdir -p --") {
			created = script
			return hostexec.Result{Output: "CREATED"}, nil
		}
		return local(ctx, hostID, script)
	}
	// The folder exists in the test (the probe runs locally), as it would
	// after the script.
	out, err := deps.wsCreate(context.Background(), ai.LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{"hostId": ws.HostID, "root": ws.Root, "owner": "deploy", "git": true}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(created, "chown 'deploy':") || !strings.Contains(created, "git init") || strings.Contains(created, "\t") {
		t.Fatalf("script:\n%s", created)
	}
	opened := out.(map[string]any)["workspace"].(ai.Workspace)
	if !opened.Writable || opened.Root == "" {
		t.Fatalf("workspace: %+v", opened)
	}
	if _, err := deps.wsCreate(context.Background(), ai.LocalCall{UserID: "u1", Role: "admin", Arguments: map[string]any{"hostId": ws.HostID, "root": "/etc/app"}}); err == nil {
		t.Fatal("a folder under /etc was made a workspace")
	}
}

// TestStaticReleases runs the static release script itself: two releases,
// a rollback, and a failed check that puts the previous release back. It
// needs real symbolic links, so it runs on Linux (CI), not on Windows.
func TestStaticReleases(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs symbolic links")
	}
	deps, ws, dir := editDeps(t)
	if err := os.MkdirAll(filepath.Join(dir, "dist"), 0o755); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	local := deps.workspaceRun
	deps.workspaceRun = func(ctx context.Context, hostID, script string) (hostexec.Result, error) {
		// The test runs unprivileged in a temporary folder instead of /var/www.
		script = strings.ReplaceAll(script, sudoLine, "S=\n")
		script = strings.ReplaceAll(script, shQuote("/var/www/e2e-shop"), shQuote(target))
		script = strings.ReplaceAll(script, "$S chown -R root:root \"$N\" && ", "")
		return local(ctx, hostID, script)
	}
	ctx := ai.WithRequestID(context.Background(), "run1")
	release := func(content string, extra map[string]any) map[string]any {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "dist", "index.html"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		arguments := map[string]any{"mode": "static", "name": "e2e-shop", "skipBuild": true}
		for key, value := range extra {
			arguments[key] = value
		}
		out, err := deps.wsDeploy(ctx, wsCall(ws, arguments))
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(1100 * time.Millisecond) // release folders are named by the second
		return jsonMap(out)
	}
	current := func() string {
		data, err := os.ReadFile(filepath.Join(target, "current", "index.html"))
		if err != nil {
			return "<none>"
		}
		return string(data)
	}
	first := release("v1", nil)
	if first["verified"] != true || current() != "v1" || field(first, "replaced") != "" {
		t.Fatalf("first: %v %q", first, current())
	}
	second := release("v2", nil)
	if current() != "v2" || field(second, "replaced") != field(first, "release") {
		t.Fatalf("second: %v %q", second, current())
	}
	back, err := deps.wsDeploy(ctx, wsCall(ws, map[string]any{"mode": "static", "name": "e2e-shop", "rollback": true}))
	if err != nil || current() != "v1" {
		t.Fatalf("rollback: %v %v %q", back, err, current())
	}
	// A check that fails (nothing answers on port 1) puts v1 back.
	failed := release("v3", map[string]any{"port": float64(1)})
	if failed["verified"] != false || failed["rolledBack"] != true || current() != "v1" {
		t.Fatalf("failed check: %v %q", failed, current())
	}
	for i := 0; i < 5; i++ {
		release("more", nil)
	}
	entries, _ := os.ReadDir(filepath.Join(target, "releases"))
	if len(entries) > 6 {
		t.Fatalf("old releases kept: %d", len(entries))
	}
}
