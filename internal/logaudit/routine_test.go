package logaudit

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/cmdledger"
)

func (h *ledgerHarness) engineSends(commandID, summary string) {
	h.t.Helper()
	if err := h.service.RecordDispatch(context.Background(), Dispatch{CommandID: commandID, HostID: "h1", UserID: "security-engine", Purpose: cmdledger.PurposeOperations, Summary: summary, SentAt: h.now, Routine: true}); err != nil {
		h.t.Fatal(err)
	}
}

func (h *ledgerHarness) count(kind string) int {
	h.t.Helper()
	list, _, err := h.service.Store.List(context.Background(), Filter{HostID: "h1", Kinds: []string{kind}, Limit: 500})
	if err != nil {
		h.t.Fatal(err)
	}
	return len(list)
}

func TestRoutineCommandsAreCheckedThenSummarisedHourly(t *testing.T) {
	h := newLedgerHarness(t)
	h.ship(protocol.LogEvent{Kind: KindAgentStart, Message: "started", Fields: map[string]string{"ledger": "1"}})
	h.now = h.now.Truncate(time.Hour).Add(5 * time.Minute)
	for i := 0; i < 30; i++ {
		id := "r" + strconv.Itoa(i)
		h.engineSends(id, "exec root: status check")
		h.agentRuns(id, "exec root: status check")
	}
	// A person's command between them stays one by one.
	h.panelSends("c1", "services restart nginx")
	h.agentRuns("c1", "services restart nginx")
	if findings := h.ship(); len(findings) != 0 {
		t.Fatalf("routine commands were reported: %v", reasons(findings))
	}
	if got := h.count(KindAgentCommand); got != 2 {
		t.Fatalf("stored %d Agent entries, want only the person's 2", got)
	}
	// The chain still follows on across the entries that were not stored.
	h.engineSends("r99", "exec root: status check")
	h.agentRuns("r99", "exec root: status check")
	if findings := h.ship(); len(findings) != 0 {
		t.Fatalf("chain broke after routine entries: %v", reasons(findings))
	}
	// Within the hour nothing is summed yet.
	h.service.RollupRoutine(context.Background())
	if got := h.count(KindRoutineCommands); got != 0 {
		t.Fatalf("summarised an unfinished hour: %d", got)
	}
	h.now = h.now.Add(time.Hour + routineSettle)
	h.service.RollupRoutine(context.Background())
	list, _, err := h.service.Store.List(context.Background(), Filter{HostID: "h1", Kinds: []string{KindRoutineCommands}, Limit: 5})
	if err != nil || len(list) != 1 {
		t.Fatalf("summaries %d %v", len(list), err)
	}
	if f := list[0].Fields; f["count"] != "31" || f["engine"] != "security-engine" || f["failed"] != "0" || f["kinds"] != "1" || len(f["digest"]) != 64 {
		t.Fatalf("summary fields %v", f)
	}
	if _, ok, _ := h.service.Store.DispatchByID(context.Background(), "r1"); ok {
		t.Fatal("a summarised dispatch is still kept one by one")
	}
	if _, ok, _ := h.service.Store.DispatchByID(context.Background(), "c1"); !ok {
		t.Fatal("a person's dispatch was dropped")
	}
	if verify, err := h.service.Verify(context.Background(), "h1"); err != nil || !verify.Intact {
		t.Fatalf("host chain after summaries: %+v %v", verify, err)
	}
	// Run again: nothing more.
	h.service.RollupRoutine(context.Background())
	if got := h.count(KindRoutineCommands); got != 1 {
		t.Fatalf("summarised twice: %d", got)
	}
}

func TestRoutineEntryWithOtherTextIsKept(t *testing.T) {
	h := newLedgerHarness(t)
	h.ship(protocol.LogEvent{Kind: KindAgentStart, Message: "started", Fields: map[string]string{"ledger": "1"}})
	h.engineSends("r1", "exec root: status check")
	// The Agent ran something else under that command's ID.
	h.agentRuns("r1", "exec root: useradd ghost")
	h.ship()
	if got := h.count(KindAgentCommand); got < 1 {
		t.Fatal("an entry that does not match its routine dispatch was not stored")
	}
}

func TestRoutineChainLinksLetCatchUpMoveOn(t *testing.T) {
	h := newLedgerHarness(t)
	h.ship(protocol.LogEvent{Kind: KindAgentStart, Message: "started", Fields: map[string]string{"ledger": "1"}})
	h.engineSends("r1", "exec root: status check")
	h.agentRuns("r1", "exec root: status check")
	h.ship()
	// The panel stopped after storing a batch but before saving its position:
	// put the position back and keep the links as Ingest would have.
	state, _ := h.service.Store.Ledger(context.Background(), "h1")
	links, err := h.service.Store.RoutineChain(context.Background(), "h1", 0, 1<<40)
	if err != nil || len(links) != 0 {
		t.Fatalf("links kept after the position moved: %d %v", len(links), err)
	}
	entries := []cmdledger.Entry{}
	h.engineSends("r2", "exec root: status check")
	h.agentRuns("r2", "exec root: status check")
	for _, event := range h.pending {
		entries = append(entries, cmdledger.FromFields(event.Fields, event.Message))
	}
	if err := h.service.Store.SaveRoutineChain(context.Background(), "h1", entries); err != nil {
		t.Fatal(err)
	}
	h.pending = nil
	h.seq += 2
	h.engineSends("r3", "exec root: status check")
	h.agentRuns("r3", "exec root: status check")
	if findings := h.ship(); len(findings) != 0 {
		t.Fatalf("catch-up over kept links failed: %v (from %d)", reasons(findings), state.LastSeq)
	}
}
