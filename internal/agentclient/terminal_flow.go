package agentclient

import (
	"encoding/json"
	"sync"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// terminalFlowWindow is how much shell output may be on its way to the panel
// before the panel confirms it (T-01, 2026-11 inspection). Without it a flood
// of output filled every buffer between the Agent and the browser: Ctrl+C
// waited behind megabytes of old output and the Agent's other sessions
// stalled with it. With it the program writing the output waits instead.
const terminalFlowWindow = 128 * 1024

// terminalFlowOffer is the "opened" payload that tells the panel this Agent
// takes acknowledgements. The window applies only once the first one arrives,
// so a panel that never sends any is served as before.
var terminalFlowOffer, _ = json.Marshal(struct {
	Flow int `json:"flow"`
}{Flow: terminalFlowWindow})

// outputFlow counts shell output sent and acknowledged.
type outputFlow struct {
	mu      sync.Mutex
	changed chan struct{}
	sent    uint64
	acked   uint64
	enabled bool
	closed  bool
}

func newOutputFlow() *outputFlow { return &outputFlow{changed: make(chan struct{})} }

func (f *outputFlow) signalLocked() {
	close(f.changed)
	f.changed = make(chan struct{})
}

// wait returns once more output may be sent.
func (f *outputFlow) wait() {
	if f == nil {
		return
	}
	for {
		f.mu.Lock()
		if !f.enabled || f.closed || f.sent-f.acked < terminalFlowWindow {
			f.mu.Unlock()
			return
		}
		changed := f.changed
		f.mu.Unlock()
		<-changed
	}
}

// add counts n bytes about to be sent and returns the running total, which
// the frame carries as its sequence for the panel to acknowledge.
func (f *outputFlow) add(n int) uint64 {
	if f == nil {
		return 0
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent += uint64(n)
	return f.sent
}

func (f *outputFlow) ack(sequence uint64) {
	if f == nil {
		return
	}
	f.mu.Lock()
	f.enabled = true
	if sequence > f.acked && sequence <= f.sent {
		f.acked = sequence
	}
	f.signalLocked()
	f.mu.Unlock()
}

// close releases a sender waiting for a panel that is gone.
func (f *outputFlow) close() {
	if f == nil {
		return
	}
	f.mu.Lock()
	f.closed = true
	f.signalLocked()
	f.mu.Unlock()
}

// ack applies the panel's acknowledgement of a shell session's output.
func (o *Operations) ack(frame protocol.TunnelFrame) {
	o.mu.Lock()
	session, ok := o.sessions[frame.SessionID]
	o.mu.Unlock()
	if ok {
		session.flow.ack(frame.Sequence)
	}
}
