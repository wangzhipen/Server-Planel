package alerthub

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestEscalateUnacknowledgedOnce(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 8, 10, 0, 0, 0, time.UTC)
	hub, rec := newHub(&now)
	hub.Escalation = func(context.Context) Escalation {
		return Escalation{After: 15 * time.Minute, Channels: []string{"phone"}}
	}
	critical := hub.Fire(ctx, Signal{Source: "monitor", Key: "cpu", Level: "critical", Title: "CPU high", HostID: "h1"})
	warning := hub.Fire(ctx, Signal{Source: "monitor", Key: "mem", Level: "warning", Title: "Memory high", HostID: "h1"})
	acked := hub.Fire(ctx, Signal{Source: "monitor", Key: "disk", Level: "critical", Title: "Disk full", HostID: "h1"})
	if _, err := hub.Acknowledge(ctx, acked.EventID, "admin"); err != nil {
		t.Fatal(err)
	}
	before := rec.count()
	now = now.Add(10 * time.Minute)
	if sent := hub.escalate(ctx, now); sent != 0 {
		t.Fatalf("escalated too early: %d", sent)
	}
	now = now.Add(6 * time.Minute)
	if sent := hub.escalate(ctx, now); sent != 1 {
		t.Fatalf("escalated %d, want only the unacknowledged critical one", sent)
	}
	last := rec.messages[len(rec.messages)-1]
	if rec.count() != before+1 || last.Channels[0] != "phone" || !strings.Contains(last.Title, "CPU high") || !strings.Contains(last.Text, "16") {
		t.Fatalf("message = %+v", last)
	}
	if sent := hub.escalate(ctx, now.Add(time.Hour)); sent != 0 {
		t.Fatalf("escalated twice: %d", sent)
	}
	event, _ := hub.Get(ctx, critical.EventID)
	if event.EscalatedAt == nil {
		t.Fatal("escalation was not recorded")
	}
	// Warnings escalate only when asked.
	hub.Escalation = func(context.Context) Escalation {
		return Escalation{After: 15 * time.Minute, Channels: []string{"phone"}, Warnings: true}
	}
	if sent := hub.escalate(ctx, now); sent != 1 {
		t.Fatalf("warning escalated %d", sent)
	}
	if event, _ := hub.Get(ctx, warning.EventID); event.EscalatedAt == nil {
		t.Fatal("warning escalation was not recorded")
	}
}

func TestStatsMeasureResponse(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 8, 10, 0, 0, 0, time.UTC)
	hub, _ := newHub(&now)
	for round := 0; round < 3; round++ {
		fired := hub.Fire(ctx, Signal{Source: "monitor", Key: "cpu", Level: "critical", Title: "CPU high", HostID: "h1"})
		now = now.Add(2 * time.Minute)
		if _, err := hub.Acknowledge(ctx, fired.EventID, "admin"); err != nil {
			t.Fatal(err)
		}
		now = now.Add(8 * time.Minute)
		hub.Fire(ctx, Signal{Source: "monitor", Key: "cpu", Level: "critical", Title: "CPU high", HostID: "h1", Resolved: true})
		now = now.Add(time.Hour)
	}
	hub.Fire(ctx, Signal{Source: "probe", Key: "site", Level: "warning", Title: "Site slow", HostID: "h2"})
	stats := hub.Stats(ctx, now.Add(-7*24*time.Hour), nil, time.UTC)
	if stats.Total != 4 || stats.Critical != 3 || stats.Warning != 1 || stats.MTTA != 120 || stats.MTTR != 600 || stats.Resolved != 3 {
		t.Fatalf("stats = %+v", stats)
	}
	if stats.Noisiest[0].Title != "CPU high" || stats.Noisiest[0].Events != 3 || stats.Noisiest[0].MTTR != 600 {
		t.Fatalf("noisiest = %+v", stats.Noisiest)
	}
	if len(stats.Daily) != 8 || stats.Hosts[0].HostID != "h1" {
		t.Fatalf("daily %d hosts %+v", len(stats.Daily), stats.Hosts)
	}
	// Hosts the reader may not see are left out.
	if own := hub.Stats(ctx, now.Add(-7*24*time.Hour), map[string]bool{"h2": true}, time.UTC); own.Total != 1 {
		t.Fatalf("visible stats = %+v", own)
	}
}

func TestEscalateThroughLevelsUntilAcknowledged(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 8, 10, 0, 0, 0, time.UTC)
	hub, rec := newHub(&now)
	hub.Escalation = func(context.Context) Escalation {
		return Escalation{Steps: []EscalationStep{
			{After: 10 * time.Minute, Channels: []string{"group"}},
			{After: 30 * time.Minute, Channels: []string{"sms"}},
			{After: 60 * time.Minute, Channels: []string{"phone"}},
			{After: 90 * time.Minute, Channels: []string{"fourth"}}, // beyond three levels: ignored
		}}
	}
	fired := hub.Fire(ctx, Signal{Source: "monitor", Key: "cpu", Level: "critical", Title: "CPU high", HostID: "h1"})
	other := hub.Fire(ctx, Signal{Source: "monitor", Key: "mem", Level: "critical", Title: "Memory high", HostID: "h1"})
	channels := func() []string {
		out := []string{}
		for _, message := range rec.messages {
			if message.Kind == "alert.escalated" && strings.Contains(message.Title, "CPU") {
				out = append(out, message.Channels[0])
			}
		}
		return out
	}
	for _, minutes := range []int{5, 11, 12, 31, 61, 200} {
		hub.escalate(ctx, now.Add(time.Duration(minutes)*time.Minute))
		if minutes == 11 {
			// The memory alert is acknowledged after the first level.
			if _, err := hub.Acknowledge(ctx, other.EventID, "admin"); err != nil {
				t.Fatal(err)
			}
		}
	}
	if got := strings.Join(channels(), ","); got != "group,sms,phone" {
		t.Fatalf("levels sent %q", got)
	}
	event, _ := hub.Get(ctx, fired.EventID)
	if event.EscalationLevel != 3 {
		t.Fatalf("level %d", event.EscalationLevel)
	}
	memory := 0
	for _, message := range rec.messages {
		if message.Kind == "alert.escalated" && strings.Contains(message.Title, "Memory") {
			memory++
			if !strings.Contains(message.Title, "1/3") {
				t.Fatalf("title %q", message.Title)
			}
		}
	}
	if memory != 1 {
		t.Fatalf("acknowledged alert escalated %d times", memory)
	}
	// Levels out of order stop where the order breaks.
	rule := Escalation{Steps: []EscalationStep{{After: 30 * time.Minute, Channels: []string{"a"}}, {After: 10 * time.Minute, Channels: []string{"b"}}}}
	if len(rule.steps()) != 1 {
		t.Fatalf("steps %+v", rule.steps())
	}
}

func TestEscalationLevelIsStored(t *testing.T) {
	at := time.Date(2026, 11, 8, 10, 0, 0, 0, time.UTC)
	for _, level := range []int{1, 2, 3} {
		back, got := parseEscalated(escalatedText(&at, level))
		if back == nil || !back.Equal(at) || got != level {
			t.Fatalf("level %d: %v %d", level, back, got)
		}
	}
	// Rows written before levels existed read as level 1.
	if back, got := parseEscalated(at.Format(time.RFC3339Nano)); back == nil || got != 1 {
		t.Fatalf("old row: %v %d", back, got)
	}
	if back, got := parseEscalated(""); back != nil || got != 0 {
		t.Fatalf("empty: %v %d", back, got)
	}
}
