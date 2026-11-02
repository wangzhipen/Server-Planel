package agentclient

import (
	"context"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/fileaccess"
)

type closeCountingTerminal struct{ closed int }

func (t *closeCountingTerminal) Read([]byte) (int, error)    { return 0, nil }
func (t *closeCountingTerminal) Write(v []byte) (int, error) { return len(v), nil }
func (t *closeCountingTerminal) Close() error                { t.closed++; return nil }
func (t *closeCountingTerminal) Resize(int, int) error       { return nil }
func (t *closeCountingTerminal) Wait() error                 { return nil }

// The panel's close frame carries the session's generation. A terminal that
// ignored it stayed running on the host with whatever was in it.
func TestCloseFrameWithGenerationEndsATerminal(t *testing.T) {
	op := NewOperations(fileaccess.Policy{AllowedRoots: []string{t.TempDir()}})
	terminal := &closeCountingTerminal{}
	cancelled := false
	op.sessions["shell-1"] = processSession{cancel: func() { cancelled = true }, terminal: terminal}

	op.Handle(context.Background(), protocol.TunnelFrame{Type: "close", SessionID: "shell-1", Generation: 7}, func(protocol.TunnelFrame) error { return nil })

	if terminal.closed != 1 || !cancelled {
		t.Fatalf("closed %d times, cancelled %v", terminal.closed, cancelled)
	}
	if _, kept := op.sessions["shell-1"]; kept {
		t.Fatal("session kept after close")
	}
}
