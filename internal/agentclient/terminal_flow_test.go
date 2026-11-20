package agentclient

import (
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// Output stops at the window until the panel acknowledges it, and runs
// freely for a panel that never acknowledges anything (T-01).
func TestTerminalOutputWaitsForThePanelOnceItAcknowledges(t *testing.T) {
	value := make([]byte, 4*terminalFlowWindow)
	for i := range value {
		value[i] = 'x'
	}
	flow := newOutputFlow()
	flow.ack(0) // the panel's first acknowledgement turns the window on
	sent := make(chan uint64, 64)
	done := make(chan struct{})
	go func() {
		(&Operations{}).copyOutput("flow", &chunkReader{value: value, size: 16 * 1024}, func(frame protocol.TunnelFrame) error {
			sent <- frame.Sequence
			return nil
		}, flow)
		close(done)
	}()
	var last uint64
	for stalled := false; !stalled; {
		select {
		case last = <-sent:
		case <-time.After(300 * time.Millisecond):
			stalled = true
		}
	}
	if last < terminalFlowWindow || last >= uint64(len(value)) {
		t.Fatalf("stopped at %d bytes; want the window (%d) and not all %d", last, terminalFlowWindow, len(value))
	}
	go func() {
		for {
			select {
			case sequence := <-sent:
				flow.ack(sequence)
			case <-done:
				return
			}
		}
	}()
	flow.ack(last)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("output did not finish after acknowledgements")
	}
}

func TestTerminalOutputIgnoresTheWindowWithoutAcknowledgements(t *testing.T) {
	value := make([]byte, 4*terminalFlowWindow)
	done := make(chan struct{})
	go func() {
		(&Operations{}).copyOutput("old-panel", &chunkReader{value: value, size: 16 * 1024}, func(protocol.TunnelFrame) error { return nil }, newOutputFlow())
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a panel that never acknowledges stalled the output")
	}
}

func TestClosedFlowReleasesAWaitingSender(t *testing.T) {
	flow := newOutputFlow()
	flow.ack(0)
	flow.add(terminalFlowWindow)
	released := make(chan struct{})
	go func() { flow.wait(); close(released) }()
	flow.close()
	select {
	case <-released:
	case <-time.After(time.Second):
		t.Fatal("close did not release the sender")
	}
}
