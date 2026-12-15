package agenttunnel

import (
	"sync/atomic"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/cmdledger"
	"github.com/google/uuid"
)

// Dispatch is the panel's ledger entry for one changing command sent to an
// Agent (log audit LA2): who sent it, for which request, and what it was.
type Dispatch struct {
	CommandID string
	HostID    string
	AgentID   string
	UserID    string
	TraceID   string
	SessionID string
	Purpose   string
	Summary   string
	SentAt    time.Time
	// Routine: a background engine's read-only check, summarised per hour.
	Routine bool
}

var commandRecorder atomic.Pointer[func(Dispatch)]

// SetCommandRecorder makes every channel note the changing commands it sends
// (direct and Relay alike). nil stops recording.
func SetCommandRecorder(record func(Dispatch)) {
	if record == nil {
		commandRecorder.Store(nil)
		return
	}
	commandRecorder.Store(&record)
}

// ledger stamps a changing command with an ID before it leaves; the returned
// func notes it once the frame was written (a frame that never left is not
// something the Agent could have missed).
func ledger(session agentsession.Session, frame *protocol.TunnelFrame) func() {
	nothing := func() {}
	if frame.Type != "data" || len(frame.Payload) == 0 || frame.CommandID != "" {
		return nothing
	}
	record := commandRecorder.Load()
	if record == nil {
		return nothing
	}
	purpose := frame.Purpose
	if purpose == "" {
		purpose = string(session.Purpose)
	}
	command, ok := cmdledger.Classify(purpose, frame.Payload)
	if !ok {
		return nothing
	}
	frame.CommandID = uuid.NewString()
	trace := frame.RequestID
	if trace == "" {
		trace = session.RequestID
	}
	entry := Dispatch{
		CommandID: frame.CommandID, HostID: session.HostID, AgentID: session.AgentID, UserID: session.UserID,
		TraceID: trace, SessionID: session.ID, Purpose: command.Purpose, Summary: command.Summary, SentAt: time.Now().UTC(), Routine: session.Routine,
	}
	return func() { (*record)(entry) }
}
