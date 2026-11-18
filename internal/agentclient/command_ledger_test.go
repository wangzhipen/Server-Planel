package agentclient

import (
	"encoding/json"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/cmdledger"
)

func TestNoteCommandRecordsArrivalAndOutcome(t *testing.T) {
	entries := []cmdledger.Entry{}
	book, err := cmdledger.OpenBook(t.TempDir(), cmdledger.Key("credential"), func(entry cmdledger.Entry) { entries = append(entries, entry) })
	if err != nil {
		t.Fatal(err)
	}
	commandBook.Store(book)
	defer commandBook.Store(nil)
	payload, _ := json.Marshal(protocol.OperationRequest{Area: "services", Action: "restart", Name: "nginx"})
	frame := protocol.TunnelFrame{Type: "data", SessionID: "s1", Purpose: "operations", RequestID: "req-1", CommandID: "cmd-1", Payload: payload}
	sent := 0
	send := noteCommand(frame, func(protocol.TunnelFrame) error { sent++; return nil })
	reply, _ := json.Marshal(protocol.OperationResponse{Success: false, Error: "unit not found"})
	_ = send(protocol.TunnelFrame{Type: "data", SessionID: "s1", Payload: reply})
	_ = send(protocol.TunnelFrame{Type: "data", SessionID: "s1", Payload: reply})
	if sent != 2 || len(entries) != 2 {
		t.Fatalf("sent %d, entries %+v", sent, entries)
	}
	if entries[0].Phase != cmdledger.PhaseReceived || entries[0].Summary != "services restart nginx" || entries[0].TraceID != "req-1" {
		t.Fatalf("arrival: %+v", entries[0])
	}
	if entries[1].Phase != cmdledger.PhaseFinished || entries[1].Outcome != "failure" || entries[1].Prev != entries[0].Hash {
		t.Fatalf("outcome: %+v", entries[1])
	}
	// Frames without a command ID (reads, old panels) are not noted.
	plain := noteCommand(protocol.TunnelFrame{Type: "data", Purpose: "operations", Payload: payload}, func(protocol.TunnelFrame) error { return nil })
	_ = plain(protocol.TunnelFrame{Type: "data", Payload: reply})
	if len(entries) != 2 {
		t.Fatalf("a frame without a command ID was noted: %+v", entries)
	}
}
