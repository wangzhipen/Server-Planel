//go:build windows

package agentclient

import (
	"context"
	"encoding/json"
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
	deadline := time.After(10 * time.Second)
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
	payload, _ := json.Marshal("Write-Output V4-POWERSHELL-OK\r\n")
	operations.Handle(context.Background(), protocol.TunnelFrame{Type: "input", SessionID: "powershell-test", Payload: payload}, send)
	deadline = time.After(10 * time.Second)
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
