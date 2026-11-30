package security

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestBuildReportAndWeeklyPush(t *testing.T) {
	ctx := context.Background()
	service, sent := newTestService(t)
	now := service.Now()
	old, _, _ := service.Record(ctx, Event{Rule: "old", Title: "旧事件：x", Severity: Medium, HostID: "h1", FirstSeen: now.Add(-20 * 24 * time.Hour), LastSeen: now.Add(-20 * 24 * time.Hour)})
	_, _, _ = service.Record(ctx, Event{Rule: "ssh.failed_logins", Title: "SSH 登录失败次数异常：1.2.3.4", Severity: Medium, HostID: "h1", SourceIP: "1.2.3.4"})
	_, _, _ = service.Record(ctx, Event{Rule: "ssh.failed_logins", Title: "SSH 登录失败次数异常：5.6.7.8", Severity: Medium, HostID: "h1", SourceIP: "5.6.7.8", Fingerprint: "other"})
	critical, _, _ := service.Record(ctx, Event{Rule: "int.revshell", Title: "疑似反弹 Shell：bash", Severity: Critical, HostID: "h1"})
	_, _ = service.SetStatus(ctx, old.ID, Resolved, "admin", "", 0)

	report, err := service.BuildReport(ctx, 7)
	if err != nil {
		t.Fatal(err)
	}
	if report.New != 3 || report.NewSeverity["medium"] != 2 || report.Resolved != 1 || report.Open != 1 {
		t.Fatalf("report=%+v", report)
	}
	if len(report.TopRules) == 0 || report.TopRules[0].Rule != "ssh.failed_logins" || report.TopRules[0].Count != 2 || report.TopRules[0].Title != "SSH 登录失败次数异常" {
		t.Fatalf("rules=%+v", report.TopRules)
	}
	if len(report.TopOpen) != 1 || report.TopOpen[0].ID != critical.ID || len(report.TopSources) != 2 {
		t.Fatalf("top=%+v sources=%+v", report.TopOpen, report.TopSources)
	}
	if _, err := service.BuildReport(ctx, 0); err == nil {
		t.Fatal("days must be 1–90")
	}

	settings := DefaultSettings()
	monday := time.Date(2026, 10, 19, 9, 5, 0, 0, time.Local)
	before := len(*sent)
	service.sendWeeklyReport(ctx, settings, monday.Add(-24*time.Hour)) // Sunday
	service.sendWeeklyReport(ctx, settings, monday.Add(-time.Hour))    // Monday 08:05
	service.sendWeeklyReport(ctx, settings, monday)
	service.sendWeeklyReport(ctx, settings, monday.Add(30*time.Second)) // the same week again
	if len(*sent) != before+1 || !strings.HasPrefix((*sent)[len(*sent)-1], "info:安全中心周报") {
		t.Fatalf("sent=%v", (*sent)[before:])
	}
	settings.WeeklyReport = false
	service.sendWeeklyReport(ctx, settings, monday.Add(7*24*time.Hour))
	if len(*sent) != before+1 {
		t.Fatal("the weekly report can be turned off")
	}
	text := reportText(report, func(id string) string { return id })
	if !strings.Contains(text, "需要优先处理") || !strings.Contains(text, "疑似反弹 Shell") {
		t.Fatalf("text=%s", text)
	}
}
