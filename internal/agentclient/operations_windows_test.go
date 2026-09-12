//go:build windows

package agentclient

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
)

func TestWindowsPowerShellOperationUsesFixedExecutableAndStreamsOutput(t *testing.T) {
	operations := NewOperations(fileaccess.Policy{})
	frames := make(chan protocol.TunnelFrame, 32)
	send := func(frame protocol.TunnelFrame) error { frames <- frame; return nil }
	operations.Handle(context.Background(), protocol.TunnelFrame{Type: "open", SessionID: "powershell-test", Purpose: "powershell"}, send)
	// ConPTY startup can exceed ten seconds on a loaded Windows CI/agent host
	// while the shell initializes. Keep the assertion strict, but allow the
	// service-hosted process a bounded startup window before declaring the
	// streaming path broken.
	deadline := time.After(30 * time.Second)
	for {
		select {
		case frame := <-frames:
			if frame.Type == "opened" {
				goto opened
			}
		case <-deadline:
			t.Fatal("PowerShell did not open")
		}
	}
opened:
	// A service-hosted PowerShell must remain alive while the browser is idle
	// between opening the session and sending its first command.
	time.Sleep(750 * time.Millisecond)
	payload, _ := json.Marshal("Write-Output V4-POWERSHELL-OK\r\n")
	operations.Handle(context.Background(), protocol.TunnelFrame{Type: "input", SessionID: "powershell-test", Payload: payload}, send)
	deadline = time.After(30 * time.Second)
	for {
		select {
		case frame := <-frames:
			var text string
			_ = json.Unmarshal(frame.Payload, &text)
			if frame.Type == "data" && strings.Contains(text, "V4-POWERSHELL-OK") {
				operations.Handle(context.Background(), protocol.TunnelFrame{Type: "close", SessionID: "powershell-test"}, send)
				return
			}
		case <-deadline:
			t.Fatal("PowerShell did not stream command output")
		}
	}
}

func TestWindowsPowerShellUsesPersistentNonInteractiveProcess(t *testing.T) {
	command, args := fixedShell("powershell")
	if !filepath.IsAbs(command) || !strings.EqualFold(filepath.Base(command), "powershell.exe") {
		t.Fatalf("command = %q, want an absolute path to powershell.exe", command)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-NoExit") {
		t.Fatalf("PowerShell arguments %q do not keep the service session alive", joined)
	}
}
