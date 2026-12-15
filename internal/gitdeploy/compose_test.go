package gitdeploy

import (
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeDocker stands in for docker: images are files in $STATE holding the
// app.txt they were built from.
const fakeDocker = `#!/bin/sh
s() { echo "$1" | tr ':/' '__'; }
if [ "$1" = info ]; then [ -n "${FAKE_DOCKER_DOWN:-}" ] && exit 1; exit 0; fi
if [ "$1" = compose ]; then
  shift
  [ "$1" = version ] && exit 0
  while [ "$1" = -p ] || [ "$1" = -f ]; do shift 2; done
  case "$1" in
    build) echo "fake build"; cat app.txt > "$STATE/$(s site-web)";;
    pull) echo pulled > "$STATE/$(s nginx:1.27)";;
    config) echo site-web; echo nginx:1.27;;
    up) shift; case " $* " in *" --build "*) echo "fake build"; cat app.txt > "$STATE/$(s site-web)";; esac
        echo "running $(cat "$STATE/$(s site-web)") $*";;
  esac
  exit 0
fi
case "$1" in
  image) [ -f "$STATE/$(s "$3")" ];;
  tag) cp "$STATE/$(s "$2")" "$STATE/$(s "$3")";;
  rmi) rm -f "$STATE/$(s "$2")";;
esac
`

func TestComposeDeployRollsBackToTaggedImages(t *testing.T) {
	sh, errSh := exec.LookPath("sh")
	_, errGit := exec.LookPath("git")
	if errSh != nil || errGit != nil {
		t.Skip("needs sh and git")
	}
	if exec.Command(sh, "-c", `d=$(mktemp -d) && ln -s "$d" "$d.l" && [ -L "$d.l" ]; r=$?; rm -rf "$d" "$d.l"; exit $r`).Run() != nil {
		t.Skip("this shell has no real symbolic links")
	}
	root := t.TempDir()
	bin, state, repo, target := filepath.Join(root, "bin"), filepath.Join(root, "state"), filepath.Join(root, "repo"), filepath.Join(root, "site")
	for _, dir := range []string{bin, state, repo, target} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(fakeDocker), 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun := func(args ...string) {
		command := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	write := func(content string) {
		if err := os.WriteFile(filepath.Join(repo, "app.txt"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitRun("init", "-q", "-b", "main")
	write("v1")
	gitRun("add", ".")
	gitRun("commit", "-q", "-m", "first")
	app, err := normalize(App{Name: "site", HostID: "h", Repo: "https://example.com/site.git", Dir: "/opt/apps/site", Mode: ModeCompose})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	app.Repo, app.Dir, app.HealthSeconds = repo, target, 5
	envB64 := base64.StdEncoding.EncodeToString([]byte(envFile(nil)))
	runScript := func(release string, extra ...string) Run {
		command := exec.Command(sh, "-c", deployScript(app, envB64, release))
		command.Env = append(os.Environ(), append([]string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"), "STATE=" + state}, extra...)...)
		out, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("script: %v %s", err, out)
		}
		var run Run
		readResult(&run, string(out))
		return run
	}
	first := runScript("")
	if first.Status != "success" || !strings.Contains(first.Log, "running v1 -d --no-build") {
		t.Fatalf("first = %+v", first)
	}
	time.Sleep(1100 * time.Millisecond)
	write("v2")
	gitRun("commit", "-q", "-am", "second")
	second := runScript("")
	if second.Status != "success" || !strings.Contains(second.Log, "running v2 -d --no-build") {
		t.Fatalf("second = %+v", second)
	}
	back := runScript(first.Release)
	if back.Status != "success" || !strings.Contains(back.Log, "running v1 -d --no-build") || strings.Contains(back.Log, "fake build") {
		t.Fatalf("rollback should start the old images without building: %+v", back)
	}
	down := runScript("", "FAKE_DOCKER_DOWN=1")
	if down.Status != "failed" || down.Needs != "docker-start" {
		t.Fatalf("docker down = %+v", down)
	}
}

func TestNormalizeCompose(t *testing.T) {
	base := App{Name: "web", HostID: "h", Repo: "https://example.com/web.git", Mode: ModeCompose}
	if _, err := normalize(base); err != nil {
		t.Fatalf("compose without a deploy command: %v", err)
	}
	for _, file := range []string{"../x.yml", "a b.yml", "x;rm.yml"} {
		app := base
		app.ComposeFile = file
		if _, err := normalize(app); err == nil {
			t.Fatalf("compose file %q accepted", file)
		}
	}
	app := base
	app.Mode = "kubernetes"
	if _, err := normalize(app); err == nil {
		t.Fatal("unknown mode accepted")
	}
	app = base
	app.Mode = ""
	if _, err := normalize(app); err == nil {
		t.Fatal("command mode without a deploy command accepted")
	}
}
