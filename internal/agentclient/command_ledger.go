package agentclient

import (
	"encoding/json"
	"log"
	"sync"
	"sync/atomic"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/cmdledger"
	"github.com/dapenginfo/server-panel-v4/internal/logship"
)

// The Agent's half of the two-sided command ledger (log audit LA2): every
// changing command the panel sends carries a command ID; the Agent notes it
// when it arrives and again when it has answered, in a hash-chained file in
// its state directory, and ships each entry with the host's audit events.

var commandBook atomic.Pointer[cmdledger.Book]

// openCommandBook starts the ledger next to the log shipping state.
func openCommandBook(dir, credential string, shipper *logship.Shipper) error {
	book, err := cmdledger.OpenBook(dir, cmdledger.Key(credential), func(entry cmdledger.Entry) {
		event := protocol.LogEvent{
			Time: entry.At, Kind: logship.KindAgentCommand, Severity: "info", Outcome: entry.Outcome,
			Message: entry.Summary, Fields: entry.Fields(),
		}
		if err := shipper.Emit(event); err != nil {
			log.Printf("command ledger: ship entry %d: %v", entry.Seq, err)
		}
	})
	if err != nil {
		return err
	}
	commandBook.Store(book)
	return nil
}

// noteCommand records a changing command's arrival and returns a send that
// records how it ended: the first reply on its behalf, or an error frame.
func noteCommand(frame protocol.TunnelFrame, send func(protocol.TunnelFrame) error) func(protocol.TunnelFrame) error {
	book := commandBook.Load()
	if book == nil || frame.Type != "data" || frame.CommandID == "" {
		return send
	}
	command, ok := cmdledger.Classify(frame.Purpose, frame.Payload)
	if !ok {
		// The panel thought it a change; note it anyway, under its purpose.
		command = cmdledger.Command{Purpose: frame.Purpose}
	}
	base := cmdledger.Entry{CommandID: frame.CommandID, TraceID: frame.RequestID, Purpose: command.Purpose, Summary: command.Summary}
	received := base
	received.Phase = cmdledger.PhaseReceived
	if _, err := book.Append(received); err != nil {
		log.Printf("command ledger: note %s: %v", frame.CommandID, err)
	}
	var once sync.Once
	return func(out protocol.TunnelFrame) error {
		if out.Type == "data" || out.Type == "error" {
			once.Do(func() {
				finished := base
				finished.Phase, finished.Outcome, finished.Summary = cmdledger.PhaseFinished, replyOutcome(out), ""
				if _, err := book.Append(finished); err != nil {
					log.Printf("command ledger: finish %s: %v", frame.CommandID, err)
				}
			})
		}
		return send(out)
	}
}

// replyOutcome reads success or failure from a reply.
func replyOutcome(out protocol.TunnelFrame) string {
	if out.Type == "error" {
		return "failure"
	}
	var reply struct {
		Success *bool  `json:"success"`
		Error   string `json:"error"`
	}
	if json.Unmarshal(out.Payload, &reply) != nil {
		return ""
	}
	switch {
	case reply.Error != "":
		return "failure"
	case reply.Success != nil && *reply.Success:
		return "success"
	case reply.Success != nil:
		return "failure"
	}
	return ""
}
