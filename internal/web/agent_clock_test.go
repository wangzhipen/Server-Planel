package web

import (
	"context"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
)

func TestAgentClockSkewCorrectsSamplesAndAlertsOnce(t *testing.T) {
	now := time.Date(2026, 10, 26, 8, 36, 30, 0, time.UTC)
	behind := now.Add(-7 * time.Hour)
	skew, ok := agentClockSkew(behind.Format(time.RFC3339Nano), now)
	if !ok || skew != 7*time.Hour {
		t.Fatalf("skew=%v ok=%v", skew, ok)
	}
	if got := correctedSampleTime(behind, skew); !got.Equal(now) {
		t.Fatalf("corrected=%v", got)
	}
	if got := correctedSampleTime(now.Add(-20*time.Second), 20*time.Second); !got.Equal(now.Add(-20 * time.Second)) {
		t.Fatal("a small offset must be left alone")
	}
	// The host looks offline because of its clock: the alert is not held back.
	hub := &alerthub.Hub{Store: alerthub.NewMemoryStore(), HostDown: func(string) bool { return true }}
	clocks := &clockSkews{firing: map[string]bool{}}
	clocks.observe(hub, "h1", "web03", skew)
	clocks.observe(hub, "h1", "web03", skew)
	open, _, _ := hub.List(context.Background(), alerthub.Filter{State: alerthub.Firing})
	if len(open) != 1 || open[0].Source != "clock" || open[0].Suppressed != "" {
		t.Fatalf("open=%+v", open)
	}
	clocks.observe(hub, "h1", "web03", 3*time.Second)
	if open, _, _ = hub.List(context.Background(), alerthub.Filter{State: alerthub.Firing}); len(open) != 0 {
		t.Fatalf("still open after the clock was fixed: %+v", open)
	}
}

func TestAgentClockAlertLeftOpenByAnEarlierRunResolves(t *testing.T) {
	ctx := context.Background()
	hub := &alerthub.Hub{Store: alerthub.NewMemoryStore()}
	(&clockSkews{firing: map[string]bool{}}).observe(hub, "h1", "web03", 7*time.Hour)
	// After a restart the host reports in sync: the old alert closes.
	restarted := &clockSkews{firing: map[string]bool{}}
	restarted.observe(hub, "h1", "web03", time.Second)
	if open, _, _ := hub.List(ctx, alerthub.Filter{State: alerthub.Firing}); len(open) != 0 {
		t.Fatalf("still open after restart: %+v", open)
	}
	// A host that was always in sync records nothing.
	restarted.observe(hub, "h2", "web01", time.Second)
	if all, _, _ := hub.List(ctx, alerthub.Filter{}); len(all) != 1 {
		t.Fatalf("events %+v", all)
	}
}
