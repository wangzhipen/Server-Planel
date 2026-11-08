package security

import (
	"context"
	"testing"
	"time"
)

func TestExceptionKeepsAFindingQuietUntilItEnds(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	now := time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)
	service.Now = func() time.Time { return now }
	finding := Event{Rule: "vuln.advisory", Title: "openssl", Severity: High, HostID: "h1", Fingerprint: "vuln|h1|openssl"}
	first, _, err := service.Record(ctx, finding)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SetStatus(ctx, first.ID, Ignored, "admin", "vendor fix next month", 400); err != ErrInvalid {
		t.Fatalf("more than a year must be refused, got %v", err)
	}
	if _, err := service.SetStatus(ctx, first.ID, Resolved, "admin", "", 7); err != ErrInvalid {
		t.Fatalf("a period only goes with ignore, got %v", err)
	}
	if _, err := service.SetStatus(ctx, first.ID, Ignored, "admin", "vendor fix next month", 30); err != nil {
		t.Fatal(err)
	}
	list := service.Exceptions(ctx)
	if len(list) != 1 || list[0].EventID != first.ID || list[0].Note != "vendor fix next month" || !list[0].Until.Equal(now.Add(30*24*time.Hour)) {
		t.Fatalf("exceptions=%+v", list)
	}
	// Found again while accepted: no new event.
	if again, created, _ := service.Record(ctx, finding); created || again.ID != "" {
		t.Fatalf("an accepted finding must stay quiet: %+v %v", again, created)
	}
	if service.Exceptions(ctx)[0].Suppressed != 1 {
		t.Fatal("suppressions are counted")
	}
	// A fresh service reads the saved exception.
	reloaded := NewService(service.Store, nil)
	reloaded.Now = service.Now
	if _, created, _ := reloaded.Record(ctx, finding); created {
		t.Fatal("exceptions survive a restart")
	}
	// After the period the finding opens again: the re-check.
	now = now.Add(31 * 24 * time.Hour)
	if _, created, _ := service.Record(ctx, finding); !created {
		t.Fatal("an expired exception must let the finding open again")
	}
	if len(service.Exceptions(ctx)) != 0 {
		t.Fatal("expired exceptions are dropped")
	}
}

func TestReopeningEndsTheException(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	finding := Event{Rule: "r", Title: "t", Severity: Low, HostID: "h1"}
	first, _, _ := service.Record(ctx, finding)
	if _, err := service.SetStatus(ctx, first.ID, Ignored, "admin", "", 7); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SetStatus(ctx, first.ID, Open, "admin", "", 0); err != nil {
		t.Fatal(err)
	}
	if len(service.Exceptions(ctx)) != 0 {
		t.Fatal("reopening ends the exception")
	}
	second, _, _ := service.Record(ctx, finding)
	if _, err := service.SetStatus(ctx, second.ID, Ignored, "admin", "", 7); err != nil {
		t.Fatal(err)
	}
	if _, err := service.EndException(ctx, second.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.EndException(ctx, second.ID); err != ErrNotFound {
		t.Fatalf("ending twice: %v", err)
	}
	if _, created, _ := service.Record(ctx, finding); !created {
		t.Fatal("once the exception ends, the next occurrence opens a new event")
	}
}
