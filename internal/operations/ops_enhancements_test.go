package operations

import (
	"strings"
	"testing"
)

func TestRenderSystemdUnitAndSafeCron(t *testing.T) {
	unit, err := RenderSystemdUnit(SystemdUnitSpec{
		Name:       "my-api",
		WorkingDir: "/srv/my-api",
		ExecStart:  "/usr/local/bin/my-api --port 8080",
		User:       "www-data",
		MemoryMax:  "512M",
		CPUQuota:   "100%",
		Env:        map[string]string{"ENV": "prod"},
	})
	if err != nil {
		t.Fatalf("RenderSystemdUnit failed: %v", err)
	}
	if unit.UnitPath != "/etc/systemd/system/my-api.service" || !strings.Contains(unit.Content, "MemoryMax=512M") {
		t.Fatalf("unexpected unit preview: %+v", unit)
	}
	if _, err := RenderSystemdUnit(SystemdUnitSpec{Name: "bad/name", ExecStart: "/bin/true"}); err == nil {
		t.Fatal("expected invalid unit name error")
	}

	cron, err := WrapSafeCronCommand(SafeCronSpec{
		Name:           "nightly-sync",
		Schedule:       "0 2 * * *",
		Command:        "/usr/local/bin/sync.sh",
		TimeoutSeconds: 300,
		NoOverlap:      true,
		LogFile:        "/var/log/nightly-sync.log",
	})
	if err != nil {
		t.Fatalf("WrapSafeCronCommand failed: %v", err)
	}
	if !strings.Contains(cron.CrontabLine, "flock -n /run/lock/sp-cron-nightly-sync.lock") || !strings.Contains(cron.CrontabLine, "timeout 300s") {
		t.Fatalf("unexpected safe cron line: %s", cron.CrontabLine)
	}
}
