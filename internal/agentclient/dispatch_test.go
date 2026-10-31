package agentclient

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
)

func TestFitExecResponseKeepsTheFrameUnderTheTunnelLimit(t *testing.T) {
	// Control characters encode to six bytes each.
	raw := fitExecResponse(protocol.OperationResponse{Success: true, Area: "exec", Action: "root", Output: strings.Repeat("\x01", 1<<20)})
	if len(raw) > maxTunnelFrame {
		t.Fatalf("frame is %d bytes", len(raw))
	}
	var response protocol.OperationResponse
	if err := json.Unmarshal(raw, &response); err != nil || !response.Success || !strings.Contains(response.Output, "output truncated") {
		t.Fatalf("response=%+v err=%v", response.Action, err)
	}
}

func TestCloseCancelsTheOperationContext(t *testing.T) {
	operations := NewOperations(fileaccess.Policy{AllowedRoots: []string{t.TempDir()}})
	send := func(protocol.TunnelFrame) error { return nil }
	operations.Handle(context.Background(), protocol.TunnelFrame{Type: "open", SessionID: "op-1", Purpose: "operations"}, send)
	ctx := operations.operationContext("op-1")
	if ctx.Err() != nil {
		t.Fatal("context is already cancelled")
	}
	operations.Handle(context.Background(), protocol.TunnelFrame{Type: "close", SessionID: "op-1"}, send)
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("close did not cancel the running operation")
	}
}

func TestDroppedTunnelForgetsTheOperationSession(t *testing.T) {
	operations := NewOperations(fileaccess.Policy{AllowedRoots: []string{t.TempDir()}})
	parent, cancel := context.WithCancel(context.Background())
	operations.Handle(parent, protocol.TunnelFrame{Type: "open", SessionID: "op-1", Purpose: "operations"}, func(protocol.TunnelFrame) error { return nil })
	cancel()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		operations.mu.Lock()
		left := len(operations.opSessions)
		operations.mu.Unlock()
		if left == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the session outlived its tunnel")
}

func TestDispatchKeepsOneFileSessionInOrder(t *testing.T) {
	root := t.TempDir()
	operations := NewOperations(fileaccess.Policy{AllowedRoots: []string{root}})
	var mu sync.Mutex
	var replies []protocol.TunnelFrame
	send := func(frame protocol.TunnelFrame) error {
		mu.Lock()
		defer mu.Unlock()
		replies = append(replies, frame)
		return nil
	}
	ctx := context.Background()
	operations.Dispatch(ctx, protocol.TunnelFrame{Type: "open", SessionID: "file-1", Purpose: "file"}, send)
	raw := func(request protocol.FileRequest) []byte { data, _ := json.Marshal(request); return data }
	for _, name := range []string{"a", "a/b", "a/b/c", "a/b/c/d"} {
		operations.Dispatch(ctx, protocol.TunnelFrame{Type: "data", SessionID: "file-1", Purpose: "file", Payload: raw(protocol.FileRequest{Action: "mkdir", Path: root + "/" + name})}, send)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		count := len(replies)
		mu.Unlock()
		if count >= 5 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(replies) < 5 {
		t.Fatalf("replies=%d", len(replies))
	}
	for _, reply := range replies {
		if reply.Type == "error" {
			t.Fatalf("a nested mkdir failed, so the session ran out of order: %s", reply.Error)
		}
	}
	operations.Dispatch(ctx, protocol.TunnelFrame{Type: "close", SessionID: "file-1"}, send)
}
