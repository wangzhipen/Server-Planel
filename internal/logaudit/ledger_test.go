package logaudit

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/cmdledger"
)

// ledgerHarness is a service with a movable clock and an Agent-side ledger
// book whose entries are shipped as the Agent would.
type ledgerHarness struct {
	t       *testing.T
	service *Service
	now     time.Time
	book    *cmdledger.Book
	pending []protocol.LogEvent
	seq     int64
}

func newLedgerHarness(t *testing.T) *ledgerHarness {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	grace := dispatchGrace
	dispatchGrace = 20 * time.Millisecond
	t.Cleanup(func() { dispatchGrace = grace; db.Close() })
	h := &ledgerHarness{t: t, now: testNow}
	key := cmdledger.Key("agent-credential")
	h.service = &Service{Store: NewSQLStore(db, []byte("chain-key")), Now: func() time.Time { return h.now }, LedgerKey: func(context.Context, string) []byte { return key }}
	h.book, err = cmdledger.OpenBook(t.TempDir(), key, func(entry cmdledger.Entry) {
		h.pending = append(h.pending, protocol.LogEvent{Kind: KindAgentCommand, Time: entry.At, Outcome: entry.Outcome, Message: entry.Summary, Fields: entry.Fields()})
	})
	if err != nil {
		t.Fatal(err)
	}
	h.book.Now = func() time.Time { return h.now }
	return h
}

// ship sends what the Agent has buffered plus extra events, numbered.
func (h *ledgerHarness) ship(extra ...protocol.LogEvent) []Event {
	h.t.Helper()
	events := append(h.pending, extra...)
	h.pending = nil
	for index := range events {
		h.seq++
		events[index].Source, events[index].Seq = "agent", h.seq
		if events[index].Time == "" {
			events[index].Time = h.now.Format(time.RFC3339Nano)
		}
	}
	if _, err := h.service.Ingest(context.Background(), "h1", []protocol.LogSourceState{{Source: "agent", Epoch: "e1"}}, events); err != nil {
		h.t.Fatal(err)
	}
	list, _, err := h.service.Store.List(context.Background(), Filter{HostID: "h1", Kinds: []string{KindLedgerCheck}, Limit: 50})
	if err != nil {
		h.t.Fatal(err)
	}
	return list
}

func (h *ledgerHarness) agentRuns(commandID, summary string) {
	h.t.Helper()
	for _, phase := range []string{cmdledger.PhaseReceived, cmdledger.PhaseFinished} {
		entry := cmdledger.Entry{CommandID: commandID, TraceID: "req-" + commandID, Purpose: cmdledger.PurposeOperations, Summary: summary, Phase: phase}
		if phase == cmdledger.PhaseFinished {
			entry.Summary, entry.Outcome = "", "success"
		}
		if _, err := h.book.Append(entry); err != nil {
			h.t.Fatal(err)
		}
	}
}

func (h *ledgerHarness) panelSends(commandID, summary string) {
	h.t.Helper()
	if err := h.service.RecordDispatch(context.Background(), Dispatch{CommandID: commandID, HostID: "h1", UserID: "u-alice", TraceID: "req-" + commandID, Purpose: cmdledger.PurposeOperations, Summary: summary, SentAt: h.now}); err != nil {
		h.t.Fatal(err)
	}
}

func reasons(events []Event) []string {
	out := []string{}
	for _, event := range events {
		out = append(out, event.Fields["reason"])
	}
	return out
}

func TestLedgerMatchesWhatBothSidesSaw(t *testing.T) {
	h := newLedgerHarness(t)
	start := protocol.LogEvent{Kind: KindAgentStart, Message: "started", Fields: map[string]string{"ledger": "1"}}
	if findings := h.ship(start); len(findings) != 0 {
		t.Fatalf("findings before any command: %v", reasons(findings))
	}
	h.now = h.now.Add(time.Minute)
	h.panelSends("c1", "services restart nginx")
	h.agentRuns("c1", "services restart nginx")
	if findings := h.ship(); len(findings) != 0 {
		t.Fatalf("a matched command was reported: %v", reasons(findings))
	}
	dispatch, ok, err := h.service.Store.DispatchByID(context.Background(), "c1")
	if err != nil || !ok || dispatch.State != DispatchMatched || dispatch.Outcome != "success" || dispatch.FinishedAt.IsZero() {
		t.Fatalf("dispatch not confirmed: %+v %v", dispatch, err)
	}
	// The Agent runs something the panel never sent: critical.
	h.agentRuns("c9", "exec root: useradd ghost")
	findings := h.ship()
	if len(findings) != 1 || findings[0].Fields["reason"] != LedgerAgentOnly || findings[0].Severity != SeverityCritical {
		t.Fatalf("agent-only command not found: %v", reasons(findings))
	}
}

func TestLedgerReportsMissingLateAndBrokenChains(t *testing.T) {
	h := newLedgerHarness(t)
	h.ship(protocol.LogEvent{Kind: KindAgentStart, Message: "started", Fields: map[string]string{"ledger": "1"}})
	h.now = h.now.Add(time.Minute)
	h.panelSends("c2", "docker remove shop-db")
	// Nothing reported before the grace period ends.
	h.now = h.now.Add(MissingAfter - time.Minute)
	h.service.CheckOverdue(context.Background())
	if findings := h.ship(); len(findings) != 0 {
		t.Fatalf("reported too early: %v", reasons(findings))
	}
	h.now = h.now.Add(2 * time.Minute)
	h.service.CheckOverdue(context.Background())
	findings := h.ship()
	if len(findings) != 1 || findings[0].Fields["reason"] != LedgerPanelOnly {
		t.Fatalf("missing command not reported: %v", reasons(findings))
	}
	// It turns up after all (the Agent was offline and buffered it).
	h.agentRuns("c2", "docker remove shop-db")
	findings = h.ship()
	if len(findings) != 2 || findings[0].Fields["reason"] != LedgerLate {
		t.Fatalf("late arrival not noted: %v", reasons(findings))
	}
	// Someone edits an entry on the host before it ships.
	h.panelSends("c3", "services stop sshd")
	h.agentRuns("c3", "services stop sshd")
	h.pending[0].Message = "services status sshd"
	findings = h.ship()
	if findings[0].Fields["reason"] != LedgerChain || findings[0].Severity != SeverityCritical {
		t.Fatalf("altered ledger not found: %v", reasons(findings))
	}
}

func TestLedgerAcceptsTextAnOldAgentRedactedTwice(t *testing.T) {
	h := newLedgerHarness(t)
	h.ship(protocol.LogEvent{Kind: KindAgentStart, Message: "started", Fields: map[string]string{"ledger": "1"}})
	sent := "exec root: grep -e 'useradd|passwd:[REDACTED] for root' /var/log/auth.log"
	h.panelSends("c5", sent)
	h.agentRuns("c5", sent)
	h.pending[0].Message = strings.Replace(sent, "[REDACTED]", "[REDACTED]]]", 1)
	if findings := h.ship(); len(findings) != 0 {
		t.Fatalf("a second redaction was reported as tampering: %v", reasons(findings))
	}
	// Any other edit around a placeholder is still found.
	h.panelSends("c6", sent)
	h.agentRuns("c6", sent)
	h.pending[0].Message = strings.Replace(sent, "useradd", "userdel", 1)
	if findings := h.ship(); len(findings) != 1 || findings[0].Fields["reason"] != LedgerChain {
		t.Fatalf("altered text not found: %v", reasons(findings))
	}
}

func TestLedgerOfAnAgentWithoutOneIsNotCompared(t *testing.T) {
	h := newLedgerHarness(t)
	h.panelSends("c4", "services restart nginx")
	h.now = h.now.Add(2 * MissingAfter)
	h.service.CheckOverdue(context.Background())
	if findings := h.ship(); len(findings) != 0 {
		t.Fatalf("an old Agent's commands were reported missing: %v", reasons(findings))
	}
}

func TestAttributeSaysWhoAHostEventWasBy(t *testing.T) {
	at := testNow
	dispatches := []Dispatch{
		{CommandID: "old", UserID: "u-bob", TraceID: "t-old", SentAt: at.Add(-10 * time.Minute)},
		{CommandID: "c1", UserID: "u-alice", TraceID: "t1", SentAt: at.Add(-3 * time.Second), FinishedAt: at.Add(time.Second)},
	}
	sessions := []TerminalSession{{RecordingID: "rec-1", UserID: "u-carol", StartedAt: at.Add(-time.Hour), EndedAt: at.Add(time.Hour)}}
	cases := []struct {
		event Event
		want  Attribution
	}{
		{Event{ID: "e1", Kind: KindAccountCreated, At: at}, Attribution{EventID: "e1", Kind: AttrPanel, UserID: "u-alice", TraceID: "t1", CommandID: "c1"}},
		// A remote login is never a command's doing.
		{Event{ID: "e2", Kind: KindLoginSuccess, Origin: "203.0.113.9", At: at}, Attribution{EventID: "e2", Kind: AttrOutside}},
		// Long after the command: the terminal session explains it.
		{Event{ID: "e3", Kind: KindPrivilege, At: at.Add(10 * time.Minute)}, Attribution{EventID: "e3", Kind: AttrSession, UserID: "u-carol", RecordingID: "rec-1", OffsetMs: (70 * time.Minute).Milliseconds()}},
		{Event{ID: "e4", Kind: KindPackageChanged, At: at.Add(3 * time.Hour)}, Attribution{EventID: "e4", Kind: AttrSystem}},
		{Event{ID: "e5", Kind: KindAccountDeleted, At: at.Add(3 * time.Hour)}, Attribution{EventID: "e5", Kind: AttrOutside}},
	}
	for _, item := range cases {
		if got := Attribute(item.event, dispatches, sessions); got != item.want {
			t.Errorf("%s: got %+v, want %+v", item.event.ID, got, item.want)
		}
	}
}

func TestRepeatedContainerCommandIsTheSystems(t *testing.T) {
	now := time.Now()
	event := Event{ID: "e", Kind: KindContainerExec, At: now, Fields: map[string]string{"repeated": "359"}}
	dispatch := []Dispatch{{CommandID: "c", UserID: "admin", SentAt: now.Add(-time.Second)}}
	if got := Attribute(event, dispatch, nil); got.Kind != AttrSystem {
		t.Fatalf("%+v", got)
	}
	event.Fields = nil
	if got := Attribute(event, dispatch, nil); got.Kind != AttrPanel {
		t.Fatalf("%+v", got)
	}
}

func TestIngestStoresAttributionAndFindsByTraceAndUser(t *testing.T) {
	h := newLedgerHarness(t)
	h.panelSends("c5", "exec root: useradd backup")
	h.ship(protocol.LogEvent{Kind: KindAccountCreated, Actor: "root", Target: "backup", Message: "new user", Time: h.now.Add(2 * time.Second).Format(time.RFC3339Nano)})
	ctx := context.Background()
	byTrace, _, err := h.service.Store.List(ctx, Filter{TraceID: "req-c5"})
	if err != nil || len(byTrace) != 1 || byTrace[0].Kind != KindAccountCreated {
		t.Fatalf("trace lookup: %+v %v", byTrace, err)
	}
	byUser, _, err := h.service.Store.List(ctx, Filter{AttributedTo: "u-alice"})
	if err != nil || len(byUser) != 1 {
		t.Fatalf("user lookup: %+v %v", byUser, err)
	}
	attributions, err := h.service.Store.Attributions(ctx, []string{byTrace[0].ID})
	if err != nil || attributions[byTrace[0].ID].Kind != AttrPanel {
		t.Fatalf("attribution not stored: %+v %v", attributions, err)
	}
}

func TestLedgerEntryAheadOfThePanelsRecordIsNotReported(t *testing.T) {
	h := newLedgerHarness(t)
	h.ship(protocol.LogEvent{Kind: KindAgentStart, Message: "started", Fields: map[string]string{"ledger": "1"}})
	dispatchGrace = 5 * time.Second
	h.agentRuns("c1", "services restart nginx")
	recorded := make(chan error, 1)
	go func() {
		time.Sleep(200 * time.Millisecond)
		recorded <- h.service.RecordDispatch(context.Background(), Dispatch{CommandID: "c1", HostID: "h1", Purpose: cmdledger.PurposeOperations, Summary: "services restart nginx", SentAt: h.now})
	}()
	findings := h.ship()
	if err := <-recorded; err != nil {
		t.Fatal(err)
	}
	if len(findings) != 0 {
		t.Fatalf("a command being recorded was reported: %v", reasons(findings))
	}
	if dispatch, ok, err := h.service.Store.DispatchByID(context.Background(), "c1"); err != nil || !ok || dispatch.State != DispatchMatched {
		t.Fatalf("%+v %v", dispatch, err)
	}
}
