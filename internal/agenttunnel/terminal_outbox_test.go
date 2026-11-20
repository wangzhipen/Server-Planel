package agenttunnel

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// A browser that stops reading must not stop the panel taking the Agent's
// output: the oldest output is dropped and the browser is told (T-01).
func TestTerminalRelayDropsOldOutputForASlowBrowser(t *testing.T) {
	chunk, _ := json.Marshal(string(make([]byte, 32*1024)))
	frames := make(chan protocol.TunnelFrame)
	receive := func(ctx context.Context) (protocol.TunnelFrame, error) {
		select {
		case frame, ok := <-frames:
			if !ok {
				return protocol.TunnelFrame{}, ErrSession
			}
			return frame, nil
		case <-ctx.Done():
			return protocol.TunnelFrame{}, ctx.Err()
		}
	}
	gate := make(chan struct{})
	var written []any
	write := func(value any) error {
		<-gate
		written = append(written, value)
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { relayTerminal(ctx, receive, write); close(done) }()
	// 4 MiB arrives while the browser takes nothing.
	for i := 0; i < 128; i++ {
		select {
		case frames <- protocol.TunnelFrame{Type: "data", SessionID: "s", Payload: chunk}:
		case <-time.After(2 * time.Second):
			t.Fatalf("frame %d waited for the browser", i)
		}
	}
	frames <- protocol.TunnelFrame{Type: "closed", SessionID: "s"}
	close(frames)
	close(gate)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("relay did not finish")
	}
	omitted, last := 0, written[len(written)-1]
	for _, value := range written {
		if notice, ok := value.(map[string]any); ok && notice["type"] == "omitted" {
			omitted += notice["bytes"].(int)
		}
	}
	if omitted == 0 {
		t.Fatal("the browser was not told output was dropped")
	}
	if frame, ok := last.(protocol.TunnelFrame); !ok || frame.Type != "closed" {
		t.Fatalf("last frame %#v, want closed", last)
	}
	if len(written) > 40 {
		t.Fatalf("%d frames reached the browser; the backlog is not bounded", len(written))
	}
}
