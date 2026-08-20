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

func TestTerminalUTF8(t *testing.T) {
	operations := NewOperations(fileaccess.Policy{})
	frames := make(chan protocol.TunnelFrame, 64)
	send := func(frame protocol.TunnelFrame) error { frames <- frame; return nil }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	operations.Handle(ctx, protocol.TunnelFrame{Type: "open", SessionID: "utf8", Purpose: "powershell"}, send)
	waitForTerminalFrame(t, frames, "opened", "")
	resize, _ := json.Marshal(map[string]int{"cols": 101, "rows": 33})
	operations.Handle(ctx, protocol.TunnelFrame{Type: "resize", SessionID: "utf8", Payload: resize}, send)
	input, _ := json.Marshal("Write-Output ([string]([char]0x4e2d)+[char]0x6587+[char]0x8f93+[char]0x51fa); Write-Output ('V4SIZE='+$Host.UI.RawUI.WindowSize.Width+'x'+$Host.UI.RawUI.WindowSize.Height)\r\n")
	operations.Handle(ctx, protocol.TunnelFrame{Type: "input", SessionID: "utf8", Payload: input}, send)

	deadline := time.After(15 * time.Second)
	var output strings.Builder
	for {
		select {
		case frame := <-frames:
			if frame.Type == "error" {
				t.Fatalf("terminal error: %s", frame.Error)
			}
			if frame.Type != "data" {
				continue
			}
			var text string
			_ = json.Unmarshal(frame.Payload, &text)
			output.WriteString(text)
			if strings.Contains(output.String(), "中文输出") && strings.Contains(output.String(), "V4SIZE=101x33") {
				operations.Handle(ctx, protocol.TunnelFrame{Type: "close", SessionID: "utf8"}, send)
				return
			}
		case <-deadline:
			t.Fatalf("PowerShell PTY did not return UTF-8 output and resized dimensions: %q", output.String())
		}
	}
}

func waitForTerminalFrame(t *testing.T, frames <-chan protocol.TunnelFrame, kind, marker string) protocol.TunnelFrame {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case frame := <-frames:
			if frame.Type == "error" {
				t.Fatalf("terminal error: %s", frame.Error)
			}
			if frame.Type == kind {
				if marker == "" {
					return frame
				}
				var text string
				_ = json.Unmarshal(frame.Payload, &text)
				if strings.Contains(text, marker) {
					return frame
				}
			}
		case <-deadline:
			t.Fatalf("terminal frame %q containing %q was not received", kind, marker)
		}
	}
}
