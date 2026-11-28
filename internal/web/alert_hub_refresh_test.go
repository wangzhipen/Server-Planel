package web

import (
	"context"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/alerts"
)

// A-04: an alert held while its host was offline is told once the host is
// back, and takes the host's new name; one already up to date is left alone.
func TestRefreshMonitorAlertsLiftsHoldAndRenames(t *testing.T) {
	ctx := context.Background()
	down := true
	sent := 0
	hub := &alerthub.Hub{Store: alerthub.NewMemoryStore(), HostDown: func(string) bool { return down }, Send: func(alerthub.Message) int { sent++; return 1 }}
	item := alerts.Instance{RuleID: "r1", HostID: "h1", HostName: "lab-1", RuleName: "有服务失败或反复重启", Metric: "failed_services", Severity: "warning", State: alerts.Firing}
	message := alertMessage(item, alerts.Firing)
	hub.Fire(ctx, alerthub.Signal{Source: "monitor", Key: monitorAlertKey(item), Level: message.Level, Title: message.Title, Text: message.Text, HostID: "h1"})
	event, _, _ := hub.Store.Active(ctx, "monitor", monitorAlertKey(item))
	if event.Suppressed != "host_offline" || sent != 0 {
		t.Fatalf("held=%q sent=%d", event.Suppressed, sent)
	}
	// Still offline: nothing to do.
	if n := refreshMonitorAlertItems(ctx, hub, []alerts.Instance{item}, func(string) []string { return nil }); n != 0 {
		t.Fatalf("refreshed %d while the host is offline", n)
	}
	// Back online and renamed.
	down = false
	item.HostName = "wordpress"
	if n := refreshMonitorAlertItems(ctx, hub, []alerts.Instance{item}, func(string) []string { return nil }); n != 1 {
		t.Fatalf("refreshed %d", n)
	}
	event, _, _ = hub.Store.Active(ctx, "monitor", monitorAlertKey(item))
	if event.Suppressed != "" || event.Title != "告警触发 · 有服务失败或反复重启 · wordpress" || sent != 1 {
		t.Fatalf("event %+v sent=%d", event, sent)
	}
	// Up to date: left alone, not sent again.
	if n := refreshMonitorAlertItems(ctx, hub, []alerts.Instance{item}, func(string) []string { return nil }); n != 0 || sent != 1 {
		t.Fatalf("refreshed %d sent=%d", n, sent)
	}
	// Renamed again after it was sent: the title follows, no new message.
	item.HostName = "wp-prod"
	refreshMonitorAlertItems(ctx, hub, []alerts.Instance{item}, func(string) []string { return nil })
	event, _, _ = hub.Store.Active(ctx, "monitor", monitorAlertKey(item))
	if event.Title != "告警触发 · 有服务失败或反复重启 · wp-prod" || sent != 1 {
		t.Fatalf("event %+v sent=%d", event, sent)
	}
}

func TestDeletedHostAlertsClose(t *testing.T) {
	ctx := context.Background()
	hub := &alerthub.Hub{Store: alerthub.NewMemoryStore()}
	hub.Fire(ctx, alerthub.Signal{Source: "clock", Key: "gone", Level: "warning", Title: "insp-rocky clock", HostID: "gone"})
	hub.Fire(ctx, alerthub.Signal{Source: "clock", Key: "kept", Level: "warning", Title: "web02 clock", HostID: "kept"})
	hub.Fire(ctx, alerthub.Signal{Source: "panel", Key: "panel", Level: "warning", Title: "panel"})
	// The host list could not be read: nothing closes.
	closeDeletedHostAlerts(hub, func() (map[string]bool, error) { return nil, context.DeadlineExceeded })
	if open, _, _ := hub.List(ctx, alerthub.Filter{State: alerthub.Firing}); len(open) != 3 {
		t.Fatalf("open %+v", open)
	}
	closeDeletedHostAlerts(hub, func() (map[string]bool, error) { return map[string]bool{"kept": true}, nil })
	open, _, _ := hub.List(ctx, alerthub.Filter{State: alerthub.Firing})
	if len(open) != 2 {
		t.Fatalf("open %+v", open)
	}
	for _, event := range open {
		if event.HostID == "gone" {
			t.Fatalf("deleted host's alert still open: %+v", event)
		}
	}
}
