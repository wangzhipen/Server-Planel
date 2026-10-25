//go:build windows

package agentclient

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestWindowsCronOperations(t *testing.T) {
	// The task that wrote the log may still hold it for a moment after it
	// exits, which makes t.TempDir's cleanup fail; retry the removal.
	dir, err := os.MkdirTemp("", "cron-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for i := 0; i < 50 && os.RemoveAll(dir) != nil; i++ {
			time.Sleep(100 * time.Millisecond)
		}
	})
	t.Setenv("ProgramData", dir)
	op := func(action, name, schedule, command string) string {
		out, err := windowsCronOperation(protocol.OperationRequest{Area: "cron", Action: action, Name: name, Schedule: schedule, Command: command})
		if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		return out
	}
	op("create", "backup_db", "*/5 * * * *", "echo hello 100%")
	op("create", "report", "0 2 * * 1-5", "echo report")
	list := op("list", "", "", "")
	if !strings.Contains(list, `*/5 * * * * echo hello 100\% # panel:backup_db`) || !strings.Contains(list, "0 2 * * 1-5 echo report # panel:report") {
		t.Fatalf("list:\n%s", list)
	}
	op("disable", "report", "", "")
	if list = op("list", "", "", ""); !strings.Contains(list, "# 0 2 * * 1-5 echo report # panel:report disabled") {
		t.Fatalf("disabled list:\n%s", list)
	}
	op("enable", "report", "", "")
	op("update", "backup_db", "0 * * * *", "echo updated")
	op("run", "backup_db", "", "echo ignored")
	var log string
	// The scheduled task starts cmd.exe, which can be slow on a busy machine.
	for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline) && !strings.Contains(log, "exit 0"); {
		time.Sleep(200 * time.Millisecond)
		log = op("logs", "backup_db", "", "")
	}
	if !strings.Contains(log, "updated") || !strings.Contains(log, "exit 0") {
		t.Fatalf("log:\n%s", log)
	}
	op("delete", "report", "", "")
	if list = op("list", "", "", ""); strings.Contains(list, "report") || !strings.Contains(list, "0 * * * * echo updated # panel:backup_db") {
		t.Fatalf("after delete:\n%s", list)
	}
	t.Logf("final crontab:\n%s\nlog:\n%s", list, log)
}
