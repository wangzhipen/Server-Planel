package agenttunnel

import (
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
)

func TestLedgerNotesOnlyChangingCommandsOnceSent(t *testing.T) {
	recorded := []Dispatch{}
	SetCommandRecorder(func(d Dispatch) { recorded = append(recorded, d) })
	defer SetCommandRecorder(nil)
	session := agentsession.Session{ID: "s1", UserID: "u1", HostID: "h1", AgentID: "a1", RequestID: "req-1", Purpose: agentsession.Operations}

	change := protocol.TunnelFrame{Type: "data", SessionID: "s1", Payload: MarshalPayload(protocol.OperationRequest{Area: "services", Action: "restart", Name: "nginx"})}
	noted := ledger(session, &change)
	if change.CommandID == "" {
		t.Fatal("a changing command left without a command ID")
	}
	if len(recorded) != 0 {
		t.Fatal("noted before it was sent")
	}
	noted()
	if len(recorded) != 1 || recorded[0].CommandID != change.CommandID || recorded[0].TraceID != "req-1" || recorded[0].UserID != "u1" || recorded[0].Summary != "services restart nginx" {
		t.Fatalf("dispatch: %+v", recorded)
	}

	read := protocol.TunnelFrame{Type: "data", SessionID: "s1", Payload: MarshalPayload(protocol.OperationRequest{Area: "services", Action: "list"})}
	ledger(session, &read)()
	terminal := protocol.TunnelFrame{Type: "data", SessionID: "s1", Binary: []byte("ls\n")}
	ledger(agentsession.Session{ID: "s2", Purpose: agentsession.Shell}, &terminal)()
	if read.CommandID != "" || terminal.CommandID != "" || len(recorded) != 1 {
		t.Fatalf("reads or terminal input were noted: %+v", recorded)
	}
}
