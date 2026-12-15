package logaudit

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestArchiveMovesOldEventsToSegmentsAndKeepsTheChain(t *testing.T) {
	service, db := newService(t)
	ctx := context.Background()
	service.Store.ArchiveDir = t.TempDir()
	old := testNow.Add(-40 * 24 * time.Hour)
	service.Now = func() time.Time { return old }
	events := []protocol.LogEvent{}
	for i := int64(1); i <= 5; i++ {
		item := event("auth", i, KindLoginSuccess)
		item.Time = old.Format(time.RFC3339Nano)
		events = append(events, item)
	}
	if _, err := service.Ingest(ctx, "h1", []protocol.LogSourceState{state("auth", "e1")}, events); err != nil {
		t.Fatal(err)
	}
	service.Now = func() time.Time { return testNow }
	if _, err := service.Ingest(ctx, "h1", []protocol.LogSourceState{state("auth", "e1")}, []protocol.LogEvent{event("auth", 6, KindLoginFailure)}); err != nil {
		t.Fatal(err)
	}
	service.Maintain(ctx)
	var left int
	db.QueryRow(`SELECT COUNT(*) FROM log_audit_events`).Scan(&left)
	if left != 1 {
		t.Fatalf("%d events left in the table, want 1", left)
	}
	segments, err := service.Store.Segments(ctx, "h1")
	if err != nil || len(segments) != 1 || segments[0].Events != 5 {
		t.Fatalf("segments %+v %v", segments, err)
	}
	check, err := service.Verify(ctx, "h1")
	if err != nil || !check.Intact || check.Archived != 5 || check.Checked != 6 {
		t.Fatalf("verify after archive: %+v %v", check, err)
	}
	// Lists reach into the segments, newest first, with the full count.
	list, total, err := service.Store.List(ctx, Filter{HostID: "h1", Limit: 4})
	if err != nil || total != 6 || len(list) != 4 || list[0].Kind != KindLoginFailure {
		t.Fatalf("list %d of %d %v", len(list), total, err)
	}
	page, _, _ := service.Store.List(ctx, Filter{HostID: "h1", Limit: 4, Offset: 4})
	if len(page) != 2 {
		t.Fatalf("second page %d", len(page))
	}
	recent, total, _ := service.Store.List(ctx, Filter{HostID: "h1", From: testNow.Add(-24 * time.Hour)})
	if total != 1 || len(recent) != 1 {
		t.Fatalf("recent list %d %d", len(recent), total)
	}
	only, total, _ := service.Store.List(ctx, Filter{HostID: "h1", Kinds: []string{KindLoginSuccess}})
	if total != 5 || len(only) != 5 {
		t.Fatalf("archived kind filter %d %d", len(only), total)
	}
	// A changed segment is found.
	path := filepath.Join(service.Store.ArchiveDir, segments[0].File)
	raw, _ := os.ReadFile(path)
	raw[len(raw)-5] ^= 0xff
	os.WriteFile(path, raw, 0o600)
	if check, _ := service.Verify(ctx, "h1"); check.Intact || check.Problem != "archive" {
		t.Fatalf("a changed segment was not found: %+v", check)
	}
	// Retention removes whole segments.
	service.Now = func() time.Time { return testNow.Add(200 * 24 * time.Hour) }
	if removed, err := service.Store.PurgeSegments(ctx, service.now().Add(-180*24*time.Hour), nil); err != nil || removed != 5 {
		t.Fatalf("segment retention %d %v", removed, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("the segment file is still there")
	}
}

func TestOverdueSetsAsideCommandsFromBeforeTheLedger(t *testing.T) {
	h := newLedgerHarness(t)
	h.panelSends("old", "services restart nginx")
	h.now = h.now.Add(time.Hour)
	h.service.CheckOverdue(context.Background())
	d, ok, _ := h.service.Store.DispatchByID(context.Background(), "old")
	if !ok || d.State != DispatchUnchecked {
		t.Fatalf("pre-ledger command state %q", d.State)
	}
}
