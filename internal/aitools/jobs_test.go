package aitools

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func runShell(t *testing.T, script string) string {
	t.Helper()
	out, err := exec.Command("sh", "-c", script).CombinedOutput()
	if err != nil {
		t.Fatalf("script failed: %v\n%s", err, out)
	}
	return string(out)
}

func TestJobScriptsRunStatusAndStop(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	dir := filepath.ToSlash(t.TempDir())
	id := newJobID()
	// The job waits for a file the test writes, so a slow machine cannot see
	// it finished before the first status check.
	release := filepath.Join(t.TempDir(), "go")
	command := fmt.Sprintf("echo 'it''s' working; until [ -f '%s' ]; do sleep 1; done; echo done; exit 3", filepath.ToSlash(release))
	if out := runShell(t, jobStartScript(dir, id, command, 5)); !strings.Contains(out, "STARTED") {
		t.Fatalf("start: %s", out)
	}
	if out := runShell(t, jobStatusScript(dir, id, 10)); !strings.HasPrefix(out, "RUNNING") {
		t.Fatalf("a fresh job is running: %s", out)
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// Under a full CI run each shell start takes seconds on Windows, and the
	// job was still RUNNING at a 10-second deadline (r391, stage 3). The loop
	// ends as soon as the job does, so a long deadline costs nothing.
	deadline := time.Now().Add(60 * time.Second)
	var out string
	for time.Now().Before(deadline) {
		if out = runShell(t, jobStatusScript(dir, id, 10)); strings.HasPrefix(out, "EXIT") {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !strings.HasPrefix(out, "EXIT 3") || !strings.Contains(out, "its working") || !strings.Contains(out, "done") {
		t.Fatalf("finished job: %s", out)
	}

	long := newJobID()
	runShell(t, jobStartScript(dir, long, "sleep 30", 5))
	if out := runShell(t, jobStopScript(dir, long)); !strings.Contains(out, "STOPPED") {
		t.Fatalf("stop: %s", out)
	}
	if out := runShell(t, jobStatusScript(dir, long, 5)); !strings.HasPrefix(out, "EXIT") {
		t.Fatalf("a stopped job reports an exit code: %s", out)
	}
	if out := runShell(t, jobStatusScript(dir, newJobID(), 5)); !strings.HasPrefix(out, "MISSING") {
		t.Fatalf("unknown job: %s", out)
	}
}
