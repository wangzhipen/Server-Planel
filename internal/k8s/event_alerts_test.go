package k8s

import (
	"context"
	"testing"
	"time"
)

func warningEvent(namespace, kind, name, reason string, count int, at time.Time) map[string]any {
	return map[string]any{
		"type":           "Warning",
		"reason":         reason,
		"count":          float64(count),
		"lastTimestamp":  at.UTC().Format(time.RFC3339),
		"metadata":       map[string]any{"namespace": namespace},
		"involvedObject": map[string]any{"kind": kind, "name": name, "namespace": namespace},
	}
}

func TestRepeatedWarnings(t *testing.T) {
	now := time.Now()
	series := warningEvent("default", "Pod", "db-0", "FailedMount", 0, now)
	delete(series, "lastTimestamp")
	series["series"] = map[string]any{"count": float64(7), "lastObservedTime": now.Add(-time.Minute).UTC().Format(time.RFC3339Nano)}
	normal := warningEvent("default", "Pod", "web-1", "Pulled", 9, now)
	normal["type"] = "Normal"
	events := []map[string]any{
		warningEvent("default", "Pod", "web-1", "BackOff", 3, now.Add(-2*time.Minute)),
		warningEvent("default", "Pod", "web-1", "BackOff", 3, now.Add(-5*time.Minute)),
		warningEvent("default", "Pod", "web-2", "BackOff", 2, now),
		warningEvent("default", "Pod", "old", "BackOff", 50, now.Add(-time.Hour)),
		warningEvent("", "Node", "node-1", "Rebooted", 5, now),
		series,
		normal,
	}
	groups := repeatedWarnings(events, now, warningEventWindow, warningEventThreshold, 10)
	want := []warningGroup{
		{"default/Pod/db-0 FailedMount", 7},
		{"default/Pod/web-1 BackOff", 6},
		{"Node/node-1 Rebooted", 5},
	}
	if len(groups) != len(want) {
		t.Fatalf("groups = %v", groups)
	}
	for i := range want {
		if groups[i] != want[i] {
			t.Fatalf("groups = %v, want %v", groups, want)
		}
	}
	if limited := repeatedWarnings(events, now, warningEventWindow, warningEventThreshold, 1); len(limited) != 1 || limited[0] != want[0] {
		t.Fatalf("limit keeps the most frequent: %v", limited)
	}
}

// A repeating warning fires, stays while it continues below the threshold,
// and resolves once it stops.
func TestWarningEventAlerts(t *testing.T) {
	service, api, cluster := newTestService(t)
	now := time.Now()
	service.Now = func() time.Time { return now }
	ctx := context.Background()
	open := func() []Alert {
		alerts, err := service.Store.alerts(ctx, cluster.ID, false)
		if err != nil {
			t.Fatal(err)
		}
		out := []Alert{}
		for _, alert := range alerts {
			if alert.Code == alertWarningEvents {
				out = append(out, alert)
			}
		}
		return out
	}
	set := func(events ...map[string]any) {
		api.mu.Lock()
		api.warnings = events
		api.mu.Unlock()
	}

	set(warningEvent("default", "Pod", "web-1", "BackOff", 3, now))
	service.evaluateWarningEvents(ctx, cluster)
	if alerts := open(); len(alerts) != 0 {
		t.Fatalf("three warnings are not an alert: %v", alerts)
	}

	set(warningEvent("default", "Pod", "web-1", "BackOff", 6, now))
	service.evaluateWarningEvents(ctx, cluster)
	alerts := open()
	if len(alerts) != 1 || alerts[0].Subject != "default/Pod/web-1 BackOff" || alerts[0].Value != 6 || alerts[0].State != "firing" {
		t.Fatalf("six warnings fire: %+v", alerts)
	}

	set(warningEvent("default", "Pod", "web-1", "BackOff", 2, now))
	service.evaluateWarningEvents(ctx, cluster)
	if alerts := open(); len(alerts) != 1 {
		t.Fatalf("an open alert stays while the warning continues: %+v", alerts)
	}

	now = now.Add(time.Hour)
	service.evaluateWarningEvents(ctx, cluster)
	if alerts := open(); len(alerts) != 0 {
		t.Fatalf("a warning that stopped resolves: %+v", alerts)
	}
}
