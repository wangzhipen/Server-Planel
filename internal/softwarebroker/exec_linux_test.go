//go:build linux

package softwarebroker

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestExecValidation(t *testing.T) {
	valid := protocol.OperationRequest{Area: "exec", Action: "root", Command: "id -u", TimeoutSeconds: 10, Confirm: true, Env: map[string]string{"REDISCLI_AUTH": "secret"}}
	if !validExec(valid) {
		t.Fatal("a plain request must pass")
	}
	for name, change := range map[string]func(*protocol.OperationRequest){
		"other area":       func(r *protocol.OperationRequest) { r.Area = "file" },
		"other action":     func(r *protocol.OperationRequest) { r.Action = "run" },
		"unconfirmed":      func(r *protocol.OperationRequest) { r.Confirm = false },
		"empty":            func(r *protocol.OperationRequest) { r.Command = "  " },
		"too long":         func(r *protocol.OperationRequest) { r.Command = strings.Repeat("x", MaxExecCommandBytes+1) },
		"nul byte":         func(r *protocol.OperationRequest) { r.Command = "id\x00" },
		"disallowed env":   func(r *protocol.OperationRequest) { r.Env = map[string]string{"LD_PRELOAD": "/tmp/evil.so"} },
		"nul in env value": func(r *protocol.OperationRequest) { r.Env = map[string]string{"REDISCLI_AUTH": "a\x00b"} },
	} {
		request := valid
		change(&request)
		if validExec(request) {
			t.Errorf("%s must be refused", name)
		}
	}
}

func TestRootCommandReportsOutputAndExitCode(t *testing.T) {
	requireRoot(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	output, code, err := runRootCommand(ctx, "echo hello; echo oops >&2; exit 3")
	if err != nil || code != 3 || !strings.Contains(output, "hello") || !strings.Contains(output, "oops") {
		t.Fatalf("output=%q code=%d err=%v", output, code, err)
	}
}

func TestRootCommandIsStoppedByItsTimeout(t *testing.T) {
	requireRoot(t)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, _, err := runRootCommand(ctx, "sleep 30"); err == nil {
		t.Fatal("expected a timeout")
	}
	if elapsed := time.Since(started); elapsed > 10*time.Second {
		t.Fatalf("took %s", elapsed)
	}
}

// requireRoot skips tests that run commands as root: the broker runs as root
// in production, and setting uid 0 on a child fails for any other user.
func requireRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("runs commands as root; needs to be run as root")
	}
}
