package hostapps

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"

	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

var admin = hosts.User{ID: "a", Role: "admin"}

func TestValidate(t *testing.T) {
	good := Spec{Name: "shop-api", Kind: "java", Dir: "/opt/shop", Entry: "shop.jar", Port: 8080, Env: "SPRING_PROFILES_ACTIVE=prod\n# comment\nDB_URL=jdbc:mysql://x/y?a=1"}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, spec := range map[string]Spec{
		"upper name":    {Name: "Shop", Kind: "java", Dir: "/opt/shop", Entry: "a.jar"},
		"relative dir":  {Name: "shop", Kind: "java", Dir: "opt/shop", Entry: "a.jar"},
		"root dir":      {Name: "shop", Kind: "java", Dir: "/", Entry: "a.jar"},
		"dot dot":       {Name: "shop", Kind: "node", Dir: "/opt/shop", Entry: "../x.js"},
		"entry quote":   {Name: "shop", Kind: "node", Dir: "/opt/shop", Entry: "a'.js"},
		"no command":    {Name: "shop", Kind: "command", Dir: "/opt/shop"},
		"multi-line":    {Name: "shop", Kind: "command", Dir: "/opt/shop", Command: "a\nb"},
		"bad env":       {Name: "shop", Kind: "go", Dir: "/opt/shop", Entry: "shop", Env: "1BAD=x"},
		"bad user":      {Name: "shop", Kind: "go", Dir: "/opt/shop", Entry: "shop", User: "root;id"},
		"bad port":      {Name: "shop", Kind: "go", Dir: "/opt/shop", Entry: "shop", Port: 70000},
		"unknown kind":  {Name: "shop", Kind: "ruby", Dir: "/opt/shop", Entry: "app.rb"},
		"args new line": {Name: "shop", Kind: "go", Dir: "/opt/shop", Entry: "shop", Args: "a\rb"},
	} {
		if err := spec.Validate(); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestMetaRoundTrip(t *testing.T) {
	spec := Spec{Kind: "python", Dir: "/srv/app", Entry: "main.py", Port: 8000, User: "app", Args: "--workers 2 | x", Options: "", Command: "", Description: "接口 | API"}
	back, ok := parseMeta(spec.meta())
	if !ok || back != spec {
		t.Fatalf("meta %+v -> %+v", spec, back)
	}
}

// The real script runs in a local POSIX shell with stand-ins for systemctl
// and friends, and the unit it writes is read back: the command must reach
// the shell exactly as typed after systemd's own unquoting.
func TestSaveWritesAUnitThatRunsTheCommandAsTyped(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no POSIX shell")
	}
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	project := filepath.Join(root, "project")
	for _, dir := range []string{bin, project, filepath.Join(root, "units"), filepath.Join(root, "env")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	stubs := map[string]string{
		"systemctl":  "case \"$1\" in show) case \"$*\" in *LoadState*) echo loaded;; *) printf 'active\\nrunning\\nenabled\\n4242\\n0\\nThu 2026-11-12\\napp\\n';; esac;; is-active) echo active;; esac\nexit 0\n",
		"id":         "exit 0\n",
		"stat":       "echo app\n",
		"journalctl": "echo 'Started shop.'\n",
		"ss":         "echo 'LISTEN 0 128 0.0.0.0:8080 0.0.0.0:*'\n",
		"java":       "exit 0\n",
	}
	for name, body := range stubs {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(project, "shop.jar"), []byte("jar"), 0o644); err != nil {
		t.Fatal(err)
	}
	slash := func(path string) string { return filepath.ToSlash(path) }
	oldUnits, oldEnv, oldCheck := unitDir, envDir, systemdCheck
	unitDir, envDir, systemdCheck = shellPath(slash(filepath.Join(root, "units"))), shellPath(slash(filepath.Join(root, "env"))), ""
	defer func() { unitDir, envDir, systemdCheck = oldUnits, oldEnv, oldCheck }()

	service := &Service{Run: func(_ context.Context, _ hosts.User, _ string, script string, _ time.Duration) (string, int, error) {
		cmd := exec.Command(sh, "-c", script)
		cmd.Env = append(os.Environ(), "PATH="+shellPath(slash(bin))+":/usr/bin:/bin")
		output, err := cmd.CombinedOutput()
		code := 0
		if exit, ok := err.(*exec.ExitError); ok {
			code = exit.ExitCode()
		}
		return string(output), code, nil
	}}
	spec := Spec{Name: "shop", Kind: "java", Dir: shellPath(slash(project)), Entry: "shop.jar", Options: "-Xmx512m", Args: `--name="a b" --home=$HOME --rate=100% --path=C:\x`, Port: 8080, Env: "GREETING=hello \"world\" $USER"}
	app, log, err := service.Save(context.Background(), admin, "h1", spec, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log, "Started shop.") || app.Name != "shop" || app.Active != "active" || !app.Listening || app.PID != 4242 {
		t.Fatalf("app %+v log %q", app, log)
	}
	unit, err := os.ReadFile(filepath.Join(root, "units", "sp-app-shop.service"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(unit)
	if !strings.Contains(text, "User=app\n") || !strings.Contains(text, "Restart=always") || !strings.Contains(text, "EnvironmentFile=-") {
		t.Fatalf("unit:\n%s", text)
	}
	var execStart string
	for _, line := range strings.Split(text, "\n") {
		if value, ok := strings.CutPrefix(line, "ExecStart=/bin/sh -c "); ok {
			execStart = value
		}
	}
	// systemd's escapes: $ and % doubled, quotes and backslashes escaped.
	if !strings.Contains(execStart, "$$HOME") || !strings.Contains(execStart, "100%%") || !strings.Contains(execStart, `\"a b\"`) || !strings.Contains(execStart, `C:\\x`) {
		t.Fatalf("ExecStart %s", execStart)
	}
	want := "'" + shellPath(slash(filepath.Join(bin, "java"))) + "' -Xmx512m -jar '" + spec.Dir + "/shop.jar' " + spec.Args
	if got := unescapeCommand(execStart); got != want {
		t.Fatalf("command\n got %s\nwant %s", got, want)
	}
	env, _ := os.ReadFile(filepath.Join(root, "env", "shop.env"))
	if !strings.Contains(string(env), `GREETING="hello \"world\" $USER"`) {
		t.Fatalf("env %s", env)
	}
	// A second create with the same name is refused; the unit stays.
	if _, _, err := service.Save(context.Background(), admin, "h1", spec, true); !errors.Is(err, ErrFailed) || !strings.Contains(err.Error(), "同名") {
		t.Fatalf("duplicate: %v", err)
	}
	// A missing jar is refused before anything is written.
	spec.Name, spec.Entry = "other", "missing.jar"
	if _, _, err := service.Save(context.Background(), admin, "h1", spec, true); !errors.Is(err, ErrFailed) || !strings.Contains(err.Error(), "missing.jar") {
		t.Fatalf("missing jar: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "units", "sp-app-other.service")); err == nil {
		t.Fatal("unit written for a missing jar")
	}
	apps, err := service.List(context.Background(), admin, "h1")
	if err != nil || len(apps) != 1 || apps[0].Spec.Options != "-Xmx512m" || apps[0].Spec.Args != spec.Args {
		t.Fatalf("list %+v, %v", apps, err)
	}
	if err := service.Delete(context.Background(), admin, "h1", "shop"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "units", "sp-app-shop.service")); err == nil {
		t.Fatal("unit left after delete")
	}
	if err := service.Control(context.Background(), admin, "h1", "shop", "restart"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("control of a deleted app: %v", err)
	}
}

func TestScriptsHaveNoTabs(t *testing.T) {
	spec := Spec{Name: "x", Kind: "python", Dir: "/srv/x", Entry: "main.py"}
	for _, script := range []string{spec.unit(), systemdCheck} {
		if strings.Contains(script, "\t") {
			t.Fatal("tab in a script")
		}
	}
}

func TestControlRefusesUnknownActions(t *testing.T) {
	service := &Service{Run: func(context.Context, hosts.User, string, string, time.Duration) (string, int, error) {
		t.Fatal("ran")
		return "", 0, nil
	}}
	if err := service.Control(context.Background(), admin, "h1", "shop", "kill"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if err := service.Control(context.Background(), admin, "h1", "../x", "start"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

// shellPath turns a Windows path into the form Git's sh understands.
func shellPath(path string) string {
	if len(path) > 2 && path[1] == ':' {
		return "/" + strings.ToLower(path[:1]) + path[2:]
	}
	return path
}

func TestParseProject(t *testing.T) {
	output := "echo back __JAR__ nothing\n__RT__ java openjdk version \"17.0.9\" 2023-10-17\n__RT__ node \n__RT__ python Python 3.12.3\n__DIR__ deploy\n__JAR__ target/shop-1.0.jar\n__JAR__ target/shop-1.0.jar\n__NODE__ index.js\n__BIN__ shop\n__VENV__\n__OK__\n"
	project := parseProject("/opt/shop", output)
	if !project.Exists || project.Owner != "deploy" || len(project.Jars) != 1 || project.Suggested != "java" || !project.Venv || project.Runtimes["node"] != "" || !strings.HasPrefix(project.Runtimes["python"], "Python 3.12") {
		t.Fatalf("%+v", project)
	}
	empty := parseProject("/opt/none", "__RT__ java \n__OK__\n")
	if empty.Exists || empty.Suggested != "" {
		t.Fatalf("%+v", empty)
	}
}
