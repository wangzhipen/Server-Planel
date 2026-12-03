package hostjob

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func TestScriptsAreValidShell(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no shell")
	}
	pre, body, _ := BuildScripts(DockerBuild{Context: "/srv/my app", Tag: "myapp:1.0", NoCache: true, Pull: true})
	savePre, saveBody, target, _ := SaveScripts("nginx:1.25", "/srv", "")
	loadPre, loadBody, _ := LoadScripts("/srv/it's.tar.gz")
	if target != "/srv/nginx_1.25.tar.gz" {
		t.Fatal(target)
	}
	for _, script := range []string{StartScript(NewID(), pre, body), StartScript(NewID(), savePre, saveBody), StartScript(NewID(), loadPre, loadBody), StatusScript(NewID())} {
		if output, err := exec.Command(sh, "-n", "-c", script).CombinedOutput(); err != nil {
			t.Fatalf("%v %s\n%s", err, output, script)
		}
	}
	if !strings.Contains(body, "--no-cache") || !strings.Contains(body, "--pull") || !strings.Contains(body, "-f 'Dockerfile'") {
		t.Fatal(body)
	}
}

func TestInputsAreChecked(t *testing.T) {
	var problem Problem
	for _, build := range []DockerBuild{{Context: "rel", Tag: "a"}, {Context: "/srv", Tag: "UPPER"}, {Context: "/srv", Tag: "a", Dockerfile: "../x"}, {Context: "/srv", Tag: "a;b"}} {
		if _, _, err := BuildScripts(build); !errors.As(err, &problem) {
			t.Fatalf("%+v accepted", build)
		}
	}
	if _, _, _, err := SaveScripts("nginx", "/srv", "x.zip"); !errors.As(err, &problem) {
		t.Fatal("zip accepted")
	}
	if _, _, err := LoadScripts("/srv/x.zip"); !errors.As(err, &problem) {
		t.Fatal("zip accepted")
	}
}

func TestParseStatus(t *testing.T) {
	for output, want := range map[string]string{"Step 1/3\n": "running", "done\n__EXIT__ 0\n": "done", "error\n__EXIT__ 1": "failed", "__GONE__": "failed"} {
		if got := ParseStatus(output); got.State != want {
			t.Fatalf("%q: %+v", output, got)
		}
	}
	if got := ParseStatus("a\nb\n__EXIT__ 0"); got.Log != "a\nb" {
		t.Fatal(got)
	}
	if reason, ok := Failed("x\n__FAILED__ 主机上没有 Docker\n"); !ok || reason != "主机上没有 Docker" {
		t.Fatal(reason)
	}
	if !ValidID(NewID()) || ValidID("../x") {
		t.Fatal("ids")
	}
}

func TestJobRuns(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no shell")
	}
	if output, err := exec.Command(sh, "-c", ": > /var/tmp/sp-job-probe && rm -f /var/tmp/sp-job-probe").CombinedOutput(); err != nil {
		t.Skipf("no /var/tmp: %s", output)
	}
	id := NewID()
	if output, _ := exec.Command(sh, "-c", StartScript(id, "", "echo hello; exit 3")).CombinedOutput(); !strings.Contains(string(output), "__STARTED__") {
		t.Fatal(string(output))
	}
	for range 50 {
		output, _ := exec.Command(sh, "-c", StatusScript(id)).CombinedOutput()
		if status := ParseStatus(string(output)); status.State != "running" {
			if status.State != "failed" || !strings.Contains(status.Log, "hello") {
				t.Fatal(status)
			}
			return
		}
		exec.Command(sh, "-c", "sleep 0.1").Run()
	}
	t.Fatal("the job did not end")
}
