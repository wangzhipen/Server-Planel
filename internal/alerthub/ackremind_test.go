package alerthub

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestAcknowledgedAlertsComeUpAgain(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	hub, rec := newHub(&now)
	for _, key := range []string{"a", "b"} {
		fired := hub.Fire(ctx, Signal{Source: "monitor", Key: key, Level: "critical", Title: "down " + key})
		now = now.Add(time.Minute)
		if _, err := hub.Acknowledge(ctx, fired.EventID, "admin"); err != nil {
			t.Fatal(err)
		}
	}
	hub.Fire(ctx, Signal{Source: "monitor", Key: "open", Level: "critical", Title: "not acknowledged"})
	sent := rec.count()
	now = now.Add(ackRemindCritical - time.Hour)
	if n := hub.remindAcknowledged(ctx, now); n != 0 {
		t.Fatalf("too early: %d", n)
	}
	now = now.Add(2 * time.Hour)
	if n := hub.remindAcknowledged(ctx, now); n != 2 || rec.count() != sent+1 {
		t.Fatalf("one message about both: %d, %d messages", n, rec.count()-sent)
	}
	text := rec.messages[len(rec.messages)-1].Text
	if !strings.Contains(text, "down a") || !strings.Contains(text, "down b") || strings.Contains(text, "not acknowledged") {
		t.Fatal(text)
	}
	now = now.Add(time.Hour)
	if n := hub.remindAcknowledged(ctx, now); n != 0 {
		t.Fatal("reminded twice")
	}
	now = now.Add(ackRemindCritical)
	if n := hub.remindAcknowledged(ctx, now); n != 2 {
		t.Fatalf("still unresolved: %d", n)
	}
	hub.Fire(ctx, Signal{Source: "monitor", Key: "a", Resolved: true, Title: "up a"})
	now = now.Add(ackRemindCritical + time.Hour)
	hub.Quiet = func(string, time.Time) bool { return true }
	if n := hub.remindAcknowledged(ctx, now); n != 0 {
		t.Fatal("quiet hours")
	}
	hub.Quiet = nil
	if n := hub.remindAcknowledged(ctx, now); n != 1 {
		t.Fatalf("only the one left: %d", n)
	}
}
