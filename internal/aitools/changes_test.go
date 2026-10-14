package aitools

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

func TestChangesScriptRunsAndReportsEverySection(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	out, err := exec.Command("sh", "-c", fmt.Sprintf(changesScript, 60)).CombinedOutput()
	if err != nil {
		t.Fatalf("script failed: %v\n%s", err, out)
	}
	for _, section := range []string{"== boot", "== config files", "== packages", "== services", "== logins"} {
		if !strings.Contains(string(out), section) {
			t.Fatalf("missing %s:\n%s", section, out)
		}
	}
}

func TestChangeActionSkipsReads(t *testing.T) {
	for action, want := range map[string]bool{"file.write": true, "ai.config_edit": true, "service.restart": true, "file.read": false, "auth.login": false, "api.v8.request": false, "files.list": false} {
		if got := changeAction(action); got != want {
			t.Fatalf("changeAction(%q) = %v", action, got)
		}
	}
}
