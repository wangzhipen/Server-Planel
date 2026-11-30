package logaudit

import (
	"context"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// A panel stopped after storing a batch and before saving its position must
// not report the ledger as altered; an entry that is really missing must be.
func TestLedgerCatchesUpWithStoredEntries(t *testing.T) {
	h := newLedgerHarness(t)
	ctx := context.Background()
	h.ship(protocol.LogEvent{Kind: KindAgentStart, Message: "started", Fields: map[string]string{"ledger": "1"}})
	run := func(id string) {
		h.panelSends(id, "services restart nginx")
		h.agentRuns(id, "services restart nginx")
	}
	run("c1")
	h.ship()
	before, err := h.service.Store.Ledger(ctx, "h1")
	if err != nil || before.LastSeq != 2 {
		t.Fatalf("%+v %v", before, err)
	}
	run("c2")
	h.ship()
	if err := h.service.Store.SaveLedger(ctx, "h1", before); err != nil {
		t.Fatal(err)
	}
	run("c3")
	if findings := h.ship(); len(findings) != 0 {
		t.Fatalf("reported: %v", reasons(findings))
	}
	if state, _ := h.service.Store.Ledger(ctx, "h1"); state.LastSeq != 6 {
		t.Fatalf("%+v", state)
	}
	run("c4")
	h.pending = h.pending[1:]
	if findings := h.ship(); len(findings) != 1 || findings[0].Fields["reason"] != LedgerChain {
		t.Fatalf("a missing entry was not reported: %v", reasons(findings))
	}
}
