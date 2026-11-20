package security

import (
	"context"
	"database/sql"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func newTestService(t *testing.T) (*Service, *[]string) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	store, err := NewStore(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	sent := []string{}
	service := NewService(store, func(level, key, hostID, title, text string) { sent = append(sent, level+":"+title) })
	now := time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)
	service.Now = func() time.Time { return now }
	return service, &sent
}

func TestRecordDeduplicatesOpenEventsAndRaisesSeverity(t *testing.T) {
	ctx := context.Background()
	service, sent := newTestService(t)
	first, created, err := service.Record(ctx, Event{Rule: "r", Title: "t", Severity: Low, HostID: "h", SourceIP: "1.2.3.4"})
	if err != nil || !created {
		t.Fatalf("first=%v created=%v err=%v", first, created, err)
	}
	second, created, err := service.Record(ctx, Event{Rule: "r", Title: "t2", Severity: High, HostID: "h", SourceIP: "1.2.3.4"})
	if err != nil || created || second.ID != first.ID || second.Count != 2 || second.Severity != High {
		t.Fatalf("second=%+v created=%v err=%v", second, created, err)
	}
	if len(*sent) != 1 {
		t.Fatalf("raising to high must notify once, sent=%v", *sent)
	}
	if _, err := service.SetStatus(ctx, first.ID, Resolved, "admin", "done", 0); err != nil {
		t.Fatal(err)
	}
	third, created, _ := service.Record(ctx, Event{Rule: "r", Title: "t", Severity: Low, HostID: "h", SourceIP: "1.2.3.4"})
	if !created || third.ID == first.ID {
		t.Fatal("a resolved event must not absorb a new occurrence")
	}
}

func TestWhitelistSuppressesEvents(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	if _, err := service.AddWhitelist(ctx, WhitelistEntry{Kind: WhitelistIP, Value: "10.0.0.0/8"}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.AddWhitelist(ctx, WhitelistEntry{Kind: WhitelistRule, Value: "noisy", HostID: "h1"}); err != nil {
		t.Fatal(err)
	}
	if _, created, _ := service.Record(ctx, Event{Rule: "r", Title: "t", Severity: High, SourceIP: "10.1.2.3"}); created {
		t.Fatal("whitelisted range must be suppressed")
	}
	if _, created, _ := service.Record(ctx, Event{Rule: "noisy", Title: "t", Severity: High, HostID: "h1"}); created {
		t.Fatal("whitelisted rule on its host must be suppressed")
	}
	if _, created, _ := service.Record(ctx, Event{Rule: "noisy", Title: "t", Severity: High, HostID: "h2"}); !created {
		t.Fatal("a host-scoped whitelist must not cover other hosts")
	}
	for _, bad := range []WhitelistEntry{{Kind: WhitelistIP, Value: "not-an-ip"}, {Kind: WhitelistHash, Value: "abc"}, {Kind: WhitelistPath, Value: "relative"}, {Kind: "x", Value: "y"}} {
		if _, err := service.AddWhitelist(ctx, bad); err == nil {
			t.Fatalf("invalid whitelist accepted: %+v", bad)
		}
	}
	if !service.IPWhitelisted(ctx, "any", "10.9.9.9") || service.IPWhitelisted(ctx, "any", "11.0.0.1") {
		t.Fatal("IPWhitelisted mismatch")
	}
}

func TestPanelLoginFailuresEscalateAndSuccessAfterFailuresAlerts(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	for i := 0; i < 8; i++ {
		service.ObserveLogin(ctx, LoginObservation{Username: "admin", IP: "203.0.113.9", UserAgent: "curl/8", Reason: "failed"})
	}
	events, _, _ := service.List(ctx, Filter{Status: "open"})
	if len(events) != 1 || events[0].Rule != "panel.login_failed" || events[0].Count != 8 || events[0].Severity != High {
		t.Fatalf("events=%+v", events)
	}
	service.ObserveLogin(ctx, LoginObservation{Username: "admin", UserID: "u1", IP: "203.0.113.9", UserAgent: "curl/8", Success: true})
	events, _, _ = service.List(ctx, Filter{Status: "open"})
	found := false
	for _, event := range events {
		found = found || event.Rule == "panel.login_after_failures"
	}
	if !found {
		t.Fatalf("success after failures must be flagged: %+v", events)
	}
}

func TestPanelLoginNewDeviceAndAddress(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	login := func(device, ip string) {
		service.ObserveLogin(ctx, LoginObservation{Username: "admin", UserID: "u1", IP: ip, DeviceID: device, UserAgent: "Mozilla/5.0 (Windows NT 10.0) Chrome/120", Success: true})
	}
	login("dev-a", "198.51.100.1") // first login: nothing to compare
	login("dev-a", "198.51.100.1") // known
	if _, total, _ := service.List(ctx, Filter{}); total != 0 {
		t.Fatalf("known logins must not raise events, total=%d", total)
	}
	login("dev-b", "198.51.100.1")
	login("dev-c", "192.0.2.7")
	events, _, _ := service.List(ctx, Filter{})
	rules := map[string]bool{}
	for _, event := range events {
		rules[event.Rule] = true
	}
	if !rules["panel.new_device"] || !rules["panel.new_device_and_ip"] {
		t.Fatalf("rules=%v", rules)
	}
}

func TestOverviewScoresHosts(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	_, _, _ = service.Record(ctx, Event{Rule: "a", Title: "t", Severity: Critical, HostID: "h1"})
	_, _, _ = service.Record(ctx, Event{Rule: "b", Title: "t", Severity: Medium, HostID: "h1", SourceIP: "1.1.1.1"})
	_, _, _ = service.Record(ctx, Event{Rule: "c", Title: "t", Severity: Low})
	overview, err := service.Overview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if overview.Open != 3 || overview.Score != 72 || len(overview.Hosts) != 2 || overview.Hosts[0].HostID != "h1" || overview.Hosts[0].Score != 65 {
		t.Fatalf("overview=%+v", overview)
	}
	if len(overview.TopSources) != 1 || overview.TopSources[0].IP != "1.1.1.1" {
		t.Fatalf("sources=%+v", overview.TopSources)
	}
}

func TestBrowserName(t *testing.T) {
	cases := map[string]string{
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36": "Chrome / Windows",
		"Mozilla/5.0 (Windows NT 10.0) AppleWebKit/537.36 Chrome/120.0 Safari/537.36 Edg/120.0":                       "Edge / Windows",
		"curl/8.4.0": "curl",
		"":           "",
	}
	for ua, want := range cases {
		if got := BrowserName(ua); got != want {
			t.Fatalf("BrowserName(%q)=%q want %q", ua, got, want)
		}
	}
}

func TestScoreCapsEachSeverity(t *testing.T) {
	cases := []struct {
		counts map[string]int
		want   int
	}{
		{map[string]int{}, 100},
		{map[string]int{"critical": 1}, 70},
		{map[string]int{"medium": 55}, 81},
		{map[string]int{"high": 25, "medium": 45, "low": 26}, 39},
		{map[string]int{"critical": 5, "high": 5, "medium": 5, "low": 9}, 4},
	}
	for _, item := range cases {
		if got := scoreOf(item.counts); got != item.want {
			t.Fatalf("scoreOf(%v)=%d want %d", item.counts, got, item.want)
		}
	}
}

// Every fixed finding must raise the score, however many are open.
func TestEveryFixRaisesTheScore(t *testing.T) {
	for _, severity := range []string{"critical", "high", "medium", "low"} {
		for n := 1; n <= 200; n++ {
			before, after := scoreValue(map[string]int{severity: n}), scoreValue(map[string]int{severity: n - 1})
			if after <= before {
				t.Fatalf("%s %d->%d: %.4f -> %.4f", severity, n, n-1, before, after)
			}
		}
	}
	if overallScore([]float64{50, 100}) <= overallScore([]float64{50, 90}) {
		t.Fatal("a fix on a host that is not the weakest must still raise the overall score")
	}
}

func TestAlertStillFiringOnlyKeepsRecentOpenEvents(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestService(t)
	event, _, err := service.Record(ctx, Event{Rule: "r", Title: "t", Severity: High, HostID: "h"})
	if err != nil {
		t.Fatal(err)
	}
	firing, err := service.AlertStillFiring(ctx)
	if err != nil || !firing(EventAlertKey(event.ID)) || firing("weekly-report") {
		t.Fatalf("a fresh open event must keep its alert, err=%v", err)
	}
	later := service.now().Add(alertQuiet + time.Hour)
	service.Now = func() time.Time { return later }
	firing, _ = service.AlertStillFiring(ctx)
	if firing(EventAlertKey(event.ID)) {
		t.Fatal("an event quiet for a day must let its alert close")
	}
	service.Now = func() time.Time { return later.Add(-alertQuiet - time.Hour) }
	if _, err := service.SetStatus(ctx, event.ID, Resolved, "admin", "", 0); err != nil {
		t.Fatal(err)
	}
	firing, _ = service.AlertStillFiring(ctx)
	if firing(EventAlertKey(event.ID)) {
		t.Fatal("a resolved event must let its alert close")
	}
}
