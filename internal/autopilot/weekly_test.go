package autopilot

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestTheWeeklyReportGoesOutOnceOnItsDay(t *testing.T) {
	ctx := context.Background()
	// 2026-11-09 is a Monday.
	now := time.Date(2026, 11, 9, 8, 59, 0, 0, time.UTC)
	titles := []string{}
	var channels []string
	service := &Service{Store: memoryStore{}, Location: time.UTC, Now: func() time.Time { return now }, Notify: func(_, title, _ string, to []string) int {
		titles = append(titles, title)
		channels = to
		return 1
	}}
	if _, err := service.Save(ctx, Settings{Brief: BriefSettings{Channels: []string{"mail"}}, Weekly: WeeklySettings{Enabled: true, Weekday: 1, Hour: 9}}); err != nil {
		t.Fatal(err)
	}
	service.tick(ctx)
	now = now.Add(2 * time.Minute)
	service.tick(ctx)
	service.tick(ctx)
	if len(titles) != 1 || !strings.HasPrefix(titles[0], "每周报告 11-02 – 11-09") {
		t.Fatalf("titles=%v", titles)
	}
	if len(channels) != 1 || channels[0] != "mail" {
		t.Fatalf("without its own channels the report uses the brief's: %v", channels)
	}
	now = now.Add(24 * time.Hour) // Tuesday
	service.tick(ctx)
	now = now.Add(6 * 24 * time.Hour) // next Monday
	service.tick(ctx)
	if len(titles) != 2 {
		t.Fatalf("one a week: %v", titles)
	}
	if _, err := service.Save(ctx, Settings{Weekly: WeeklySettings{Weekday: 7}}); err == nil {
		t.Fatal("weekday 7 must be refused")
	}
	if got := service.Settings(ctx); got.LastWeeklyAt == nil {
		t.Fatal("saving settings keeps the last report time")
	}
}

func TestWeeklyReportSections(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 9, 9, 0, 0, 0, time.UTC)
	service := &Service{Location: time.UTC, Now: func() time.Time { return now }, Sources: Sources{
		Security: func(context.Context) (SecuritySummary, bool) {
			return SecuritySummary{Score: 82, Open: 5, Serious: 2}, true
		},
		Backups: func(context.Context) (BackupSummary, bool) {
			return BackupSummary{Policies: 3, Behind: []string{"db", "db", "site"}}, true
		},
		Certificates: func(context.Context) []Certificate {
			return []Certificate{{Domain: "a.example", NotAfter: now.Add(10 * 24 * time.Hour)}, {Domain: "b.example", NotAfter: now.Add(90 * 24 * time.Hour)}, {Domain: "c.example", Failed: true}}
		},
		FailedTasks: func(_ context.Context, since time.Time) []FailedTask {
			if !since.Equal(now.Add(-7 * 24 * time.Hour)) {
				t.Errorf("tasks since %v", since)
			}
			return []FailedTask{{Name: "backup db"}, {Name: "backup db"}}
		},
		DiskForecasts: func() map[string]float64 { return map[string]float64{"h1": 12, "h2": 80} },
		HostName:      func(id string) string { return map[string]string{"h1": "web01"}[id] },
	}}
	report := service.Weekly(ctx)
	if report.Security.Serious != 2 || len(report.Backups.Behind) != 2 || len(report.Certificates) != 2 || report.FailedTasks != 2 || len(report.TaskNames) != 1 || len(report.Disks) != 1 {
		t.Fatalf("report=%+v", report)
	}
	_, text := report.Text(time.UTC)
	for _, want := range []string{"安全评分 82", "高危及以上 2", "2 个超期或从未成功：db、site", "a.example（10 天后到期）", "c.example（签发失败）", "web01（约 12 天）", "失败 2 个：backup db"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in\n%s", want, text)
		}
	}
	if strings.Contains(text, "b.example") {
		t.Fatal("certificates far from expiry are left out")
	}
	empty := (&Service{Now: func() time.Time { return now }}).Weekly(ctx)
	if _, text := empty.Text(time.UTC); !strings.Contains(text, "没有可汇总的数据") {
		t.Fatalf("empty report: %s", text)
	}
}
