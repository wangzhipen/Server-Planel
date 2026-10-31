package agentclient

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestRunShellCommandReportsOutputAndExitCode(t *testing.T) {
	output, code, err := runShellCommand(context.Background(), "echo out; echo err >&2; exit 3", 10)
	if err != nil || code != 3 || !strings.Contains(output, "out") || !strings.Contains(output, "err") {
		t.Fatalf("output=%q code=%d err=%v", output, code, err)
	}
}

func TestRunShellCommandKillsTheGroupAtTheDeadline(t *testing.T) {
	started := time.Now()
	_, code, err := runShellCommand(context.Background(), "sleep 30 & sleep 30", 1)
	if err == nil || code != -1 || time.Since(started) > 10*time.Second {
		t.Fatalf("code=%d err=%v after %v", code, err, time.Since(started))
	}
}
