package logaudit

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	_ "modernc.org/sqlite"
)

var testNow = time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)

func newService(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	now := testNow
	return &Service{Store: NewSQLStore(db, []byte("chain-key")), Now: func() time.Time { return now }}, db
}

func state(source, epoch string) protocol.LogSourceState {
	return protocol.LogSourceState{Source: source, Epoch: epoch, Mode: "journald"}
}

func event(source string, seq int64, kind string) protocol.LogEvent {
	return protocol.LogEvent{Source: source, Seq: seq, Kind: kind, Time: testNow.Add(-time.Minute).Format(time.RFC3339Nano), Actor: "alice", Origin: "203.0.113.9", Outcome: "success", Message: kind}
}

func kinds(events []Event) []string {
	out := []string{}
	for _, item := range events {
		out = append(out, item.Kind)
	}
	return out
}

func TestIngestChainsEventsAndSkipsRetries(t *testing.T) {
	service, _ := newService(t)
	ctx := context.Background()
	accepted, err := service.Ingest(ctx, "h1", []protocol.LogSourceState{state("auth", "e1")}, []protocol.LogEvent{event("auth", 2, KindLoginFailure), event("auth", 1, KindLoginSuccess)})
	if err != nil || accepted["auth"] != 2 {
		t.Fatalf("accepted %v, %v", accepted, err)
	}
	// The same batch again (the Agent did not see the reply) stores nothing.
	if _, err = service.Ingest(ctx, "h1", []protocol.LogSourceState{state("auth", "e1")}, []protocol.LogEvent{event("auth", 1, KindLoginSuccess), event("auth", 2, KindLoginFailure)}); err != nil {
		t.Fatal(err)
	}
	list, total, err := service.Store.List(ctx, Filter{HostID: "h1"})
	if err != nil || total != 2 {
		t.Fatalf("stored %d: %v", total, err)
	}
	if list[0].ChainSeq != 2 || list[1].ChainSeq != 1 || list[1].Kind != KindLoginSuccess {
		t.Fatalf("events are not chained in sequence order: %+v", list)
	}
	if list[0].Severity != SeverityWarning {
		t.Fatalf("a failed login is a warning, got %s", list[0].Severity)
	}
	check, err := service.Verify(ctx, "h1")
	if err != nil || !check.Intact || check.Checked != 2 {
		t.Fatalf("chain does not verify: %+v %v", check, err)
	}
}

func TestIngestRecordsGapsAndResets(t *testing.T) {
	service, _ := newService(t)
	ctx := context.Background()
	if _, err := service.Ingest(ctx, "h1", []protocol.LogSourceState{state("auth", "e1")}, []protocol.LogEvent{event("auth", 1, KindLoginSuccess), event("auth", 5, KindPrivilege)}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Ingest(ctx, "h1", []protocol.LogSourceState{state("auth", "e2")}, []protocol.LogEvent{event("auth", 1, KindLoginSuccess)}); err != nil {
		t.Fatal(err)
	}
	list, _, _ := service.Store.List(ctx, Filter{HostID: "h1", Kinds: []string{KindLogGap, KindSourceReset}})
	got := strings.Join(kinds(list), ",")
	if got != KindSourceReset+","+KindLogGap {
		t.Fatalf("want a reset and a gap, got %s", got)
	}
	for _, item := range list {
		if item.Kind == KindLogGap && item.Fields["count"] != "3" {
			t.Fatalf("gap should count three missing records: %+v", item.Fields)
		}
	}
	sources, _ := service.Store.Sources(ctx, "h1")
	if len(sources) != 1 || sources[0].Gaps != 3 || sources[0].Epoch != "e2" || sources[0].LastSeq != 1 {
		t.Fatalf("source state: %+v", sources)
	}
}

func TestIngestRefusesUnknownSourcesAndPanelKinds(t *testing.T) {
	service, _ := newService(t)
	ctx := context.Background()
	if _, err := service.Ingest(ctx, "h1", []protocol.LogSourceState{state("evil", "e1")}, nil); err == nil {
		t.Fatal("an unknown source must be refused")
	}
	if _, err := service.Ingest(ctx, "h1", nil, []protocol.LogEvent{event("auth", 1, KindLoginSuccess)}); err == nil {
		t.Fatal("events without their source state must be refused")
	}
	// An Agent can't write the panel's own kinds; the sequence still moves on.
	accepted, err := service.Ingest(ctx, "h1", []protocol.LogSourceState{state("auth", "e1")}, []protocol.LogEvent{event("auth", 1, KindLogGap), event("auth", 2, KindLoginSuccess)})
	if err != nil || accepted["auth"] != 2 {
		t.Fatalf("accepted %v, %v", accepted, err)
	}
	_, total, _ := service.Store.List(ctx, Filter{HostID: "h1"})
	if total != 1 {
		t.Fatalf("only the login should be stored, got %d", total)
	}
}

func TestIngestRedactsSecretsAndMarksFutureClocks(t *testing.T) {
	service, _ := newService(t)
	ctx := context.Background()
	raw := event("auth", 1, KindPrivilege)
	raw.Message = "sudo mysql --password=hunter22 -e select"
	raw.Fields = map[string]string{"command": "curl -H 'Authorization: Bearer abcdefghijklmnop' x", "token": "abc"}
	raw.Time = testNow.Add(time.Hour).Format(time.RFC3339Nano)
	if _, err := service.Ingest(ctx, "h1", []protocol.LogSourceState{state("auth", "e1")}, []protocol.LogEvent{raw}); err != nil {
		t.Fatal(err)
	}
	list, _, _ := service.Store.List(ctx, Filter{HostID: "h1"})
	stored := list[0]
	if strings.Contains(stored.Message, "hunter22") || strings.Contains(stored.Fields["command"], "abcdefghijklmnop") || stored.Fields["token"] != "[REDACTED]" {
		t.Fatalf("secret stored: %+v", stored)
	}
	if !stored.ClockSuspect {
		t.Fatal("an event an hour in the future must be marked")
	}
}

func TestVerifyFindsEditedAndDeletedRecords(t *testing.T) {
	service, db := newService(t)
	ctx := context.Background()
	events := []protocol.LogEvent{event("auth", 1, KindLoginSuccess), event("auth", 2, KindLoginFailure), event("auth", 3, KindPrivilege)}
	if _, err := service.Ingest(ctx, "h1", []protocol.LogSourceState{state("auth", "e1")}, events); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE log_audit_events SET actor = 'mallory' WHERE chain_seq = 2`); err != nil {
		t.Fatal(err)
	}
	check, _ := service.Verify(ctx, "h1")
	if check.Intact || check.BrokenAt != 2 || check.Problem != "changed" {
		t.Fatalf("edit not found: %+v", check)
	}
	if _, err := db.Exec(`UPDATE log_audit_events SET actor = 'alice' WHERE chain_seq = 2`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM log_audit_events WHERE chain_seq = 2`); err != nil {
		t.Fatal(err)
	}
	check, _ = service.Verify(ctx, "h1")
	if check.Intact || check.BrokenAt != 3 || check.Problem != "missing" {
		t.Fatalf("deletion not found: %+v", check)
	}
	if summary, err := service.Summary(ctx, "h1", 7); err != nil || summary.Chain.Intact {
		t.Fatalf("summary should show the broken chain: %+v %v", summary.Chain, err)
	}
}

func TestRetentionKeepsSixMonthsAndMovesTheAnchor(t *testing.T) {
	service, db := newService(t)
	ctx := context.Background()
	service.RetentionDays = func() int { return 30 }
	if service.Retention() != MinRetentionDays {
		t.Fatalf("retention below six months must be raised, got %d", service.Retention())
	}
	old := testNow.Add(-200 * 24 * time.Hour)
	service.Now = func() time.Time { return old }
	if _, err := service.Ingest(ctx, "h1", []protocol.LogSourceState{state("auth", "e1")}, []protocol.LogEvent{event("auth", 1, KindLoginSuccess), event("auth", 2, KindLoginSuccess)}); err != nil {
		t.Fatal(err)
	}
	service.Now = func() time.Time { return testNow }
	if _, err := service.Ingest(ctx, "h1", []protocol.LogSourceState{state("auth", "e1")}, []protocol.LogEvent{event("auth", 3, KindLoginFailure)}); err != nil {
		t.Fatal(err)
	}
	service.Maintain(ctx)
	var left int
	db.QueryRow(`SELECT COUNT(*) FROM log_audit_events`).Scan(&left)
	if left != 1 {
		t.Fatalf("old events should be removed, %d left", left)
	}
	check, _, ok, _ := service.Store.LastCheck(ctx, "h1")
	if !ok || !check.Intact || check.AnchorSeq != 2 {
		t.Fatalf("chain after retention: %+v", check)
	}
	// New events continue the chain after the anchor.
	if _, err := service.Ingest(ctx, "h1", []protocol.LogSourceState{state("auth", "e1")}, []protocol.LogEvent{event("auth", 4, KindLoginFailure)}); err != nil {
		t.Fatal(err)
	}
	if check, _ = service.Verify(ctx, "h1"); !check.Intact || check.HeadSeq != 4 {
		t.Fatalf("chain after more events: %+v", check)
	}
}

func TestSummaryCountsAndFailedOrigins(t *testing.T) {
	service, _ := newService(t)
	ctx := context.Background()
	events := []protocol.LogEvent{}
	for i := int64(1); i <= 4; i++ {
		item := event("auth", i, KindLoginFailure)
		item.Outcome = "failure"
		if i == 4 {
			item.Origin = "198.51.100.7"
		}
		events = append(events, item)
	}
	events = append(events, event("auth", 5, KindLoginSuccess), event("auth", 6, KindAccountCreated))
	docker := event("docker", 1, KindContainerExec)
	if _, err := service.Ingest(ctx, "h1", []protocol.LogSourceState{state("auth", "e1"), state("docker", "d1")}, append(events, docker)); err != nil {
		t.Fatal(err)
	}
	summary, err := service.Summary(ctx, "h1", 7)
	if err != nil {
		t.Fatal(err)
	}
	if summary.LoginFailure != 4 || summary.LoginSuccess != 1 || summary.AccountChanges != 1 || summary.Containers != 1 {
		t.Fatalf("counts: %+v", summary)
	}
	if len(summary.FailedOrigins) != 2 || summary.FailedOrigins[0].Value != "203.0.113.9" || summary.FailedOrigins[0].Count != 3 {
		t.Fatalf("failed origins: %+v", summary.FailedOrigins)
	}
	if len(summary.Sources) != 2 || len(summary.Recent) != 3 {
		t.Fatalf("sources %d, recent %d", len(summary.Sources), len(summary.Recent))
	}
	restricted, total, _ := service.Store.List(ctx, Filter{Restricted: true})
	if total != 0 || len(restricted) != 0 {
		t.Fatal("a member with no hosts must see nothing")
	}
}

func TestRekeySignsChainsWithTheNewKeyAndRefusesBrokenOnes(t *testing.T) {
	service, db := newService(t)
	ctx := context.Background()
	if _, err := service.Ingest(ctx, "h1", []protocol.LogSourceState{state("auth", "e1")}, []protocol.LogEvent{event("auth", 1, KindLoginSuccess), event("auth", 2, KindLoginFailure)}); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	count, err := Rekey(ctx, tx, []byte("chain-key"), []byte("new-key"))
	if err != nil || count != 2 {
		t.Fatalf("rekeyed %d: %v", count, err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if check, _ := NewSQLStore(db, []byte("new-key")).Verify(ctx, "h1"); !check.Intact {
		t.Fatalf("chain does not verify with the new key: %+v", check)
	}
	if _, err = db.Exec(`UPDATE log_audit_events SET target = 'x' WHERE chain_seq = 1`); err != nil {
		t.Fatal(err)
	}
	tx, _ = db.Begin()
	defer tx.Rollback()
	if _, err = Rekey(ctx, tx, []byte("new-key"), []byte("third-key")); err == nil {
		t.Fatal("a broken chain must not be re-signed")
	}
}
