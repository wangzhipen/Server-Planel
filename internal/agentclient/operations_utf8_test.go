package agentclient

import (
	"context"
	"encoding/json"
	"io"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
)

type byteReader struct {
	value []byte
	index int
}

func TestTerminalDrainsFinalOutputBeforeClosed(t *testing.T) {
	operations := NewOperations(fileaccess.Policy{})
	frames := make(chan protocol.TunnelFrame, 64)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	purpose, input := "shell", "printf FINAL-BEFORE-CLOSE; exit\n"
	if runtime.GOOS == "windows" {
		purpose, input = "powershell", "Write-Output 'FINAL-BEFORE-CLOSE'; exit\r\n"
	}
	operations.Handle(ctx, protocol.TunnelFrame{Type: "open", SessionID: "final-output", Purpose: purpose}, func(frame protocol.TunnelFrame) error {
		frames <- frame
		return nil
	})
	waitForTerminalFrame(t, frames, "opened", "")
	payload, _ := json.Marshal(input)
	operations.Handle(ctx, protocol.TunnelFrame{Type: "input", SessionID: "final-output", Payload: payload}, func(frame protocol.TunnelFrame) error {
		frames <- frame
		return nil
	})

	deadline := time.After(terminalReadyTimeout + 30*time.Second)
	var output strings.Builder
	for {
		select {
		case frame := <-frames:
			if frame.Type == "data" {
				var text string
				_ = json.Unmarshal(frame.Payload, &text)
				output.WriteString(text)
			}
			if frame.Type == "closed" {
				if !strings.Contains(output.String(), "FINAL-BEFORE-CLOSE") {
					t.Fatalf("terminal closed before final output was drained: %q", output.String())
				}
				if strings.Contains(output.String(), "__SERVER_PANEL_TERMINAL_READY_") {
					t.Fatalf("internal terminal startup marker leaked to the terminal client: %q", output.String())
				}
				return
			}
		case <-deadline:
			t.Fatalf("terminal did not close after final output: %q", output.String())
		}
	}
}

func (r *byteReader) Read(output []byte) (int, error) {
	if r.index == len(r.value) {
		return 0, io.EOF
	}
	output[0] = r.value[r.index]
	r.index++
	return 1, nil
}

func TestTerminalOutputPreservesSplitUTF8AndFinalBytes(t *testing.T) {
	var output strings.Builder
	(&Operations{}).copyOutput("utf8", &byteReader{value: []byte("末尾中文输出")}, func(frame protocol.TunnelFrame) error {
		var text string
		if err := json.Unmarshal(frame.Payload, &text); err != nil {
			t.Fatal(err)
		}
		output.WriteString(text)
		return nil
	})
	if output.String() != "末尾中文输出" {
		t.Fatalf("terminal output=%q", output.String())
	}
}
