package probe

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestSLAReport(t *testing.T) {
	ctx := context.Background()
	service := newTestService(t)
	from := time.Date(2026, 10, 1, 0, 0, 0, 0, time.Local)
	service.Now = func() time.Time { return from.AddDate(0, 1, 5) }
	add := func(id, name string, slo float64, ok, failed int) {
		check := Check{ID: id, Name: name, Spec: Spec{Kind: "http", Target: "https://example.com"}, Rules: Rules{SLO: slo}, Enabled: true, CreatedAt: from.AddDate(0, -1, 0)}
		if err := service.Store.SaveCheck(ctx, check); err != nil {
			t.Fatal(err)
		}
		at := from.Add(2 * time.Hour)
		for i := 0; i < ok+failed; i++ {
			run := Result{Node: RunNode, At: at.Add(time.Duration(i) * time.Minute), OK: i < ok, Latency: 100}
			if err := service.Store.AddResults(ctx, id, nil, run); err != nil {
				t.Fatal(err)
			}
		}
	}
	add("a", "shop", 99.9, 999, 1)
	add("b", "api", 99.9, 90, 10)
	add("c", "blog", 0, 10, 0)
	start := from.Add(10 * time.Hour)
	end := start.Add(90 * time.Minute)
	if err := service.Store.OpenIncident(ctx, Incident{ID: "i1", CheckID: "b", Kind: "down", StartedAt: start}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Store.ResolveIncidents(ctx, "b", "down", end); err != nil {
		t.Fatal(err)
	}
	// An outage that started the month before counts from the 1st.
	_ = service.Store.OpenIncident(ctx, Incident{ID: "i2", CheckID: "a", Kind: "down", StartedAt: from.Add(-30 * time.Minute)})
	_, _ = service.Store.ResolveIncidents(ctx, "a", "down", from.Add(15*time.Minute))
	report, err := service.SLAReport(ctx, "2026-10")
	if err != nil {
		t.Fatal(err)
	}
	if report.Partial || len(report.Rows) != 3 || report.Met != 1 || report.Missed != 1 {
		t.Fatalf("report %+v", report)
	}
	first := report.Rows[0]
	if first.CheckID != "b" || first.Met == nil || *first.Met || first.Availability != 90 || first.Incidents != 1 || first.DowntimeMinutes != 90 {
		t.Fatalf("missed row %+v", first)
	}
	if first.AllowedMinutes != 44.6 {
		t.Fatalf("allowed %v", first.AllowedMinutes)
	}
	for _, row := range report.Rows {
		if row.CheckID == "a" && (row.DowntimeMinutes != 15 || row.Met == nil || !*row.Met) {
			t.Fatalf("a %+v", row)
		}
		if row.CheckID == "c" && row.Met != nil {
			t.Fatalf("no SLO but judged %+v", row)
		}
	}
	if _, err := service.SLAReport(ctx, "2027-01"); err == nil {
		t.Fatal("future month accepted")
	}
	if _, err := service.SLAReport(ctx, "October"); err == nil {
		t.Fatal("bad month accepted")
	}
	current, err := service.SLAReport(ctx, "")
	if err != nil || !current.Partial || current.Month != "2026-11" {
		t.Fatalf("current %+v %v", current, err)
	}
}

func TestStatusPageNotices(t *testing.T) {
	ctx := context.Background()
	service := newTestService(t)
	now := time.Date(2026, 11, 8, 10, 0, 0, 0, time.UTC)
	service.Now = func() time.Time { return now }
	check, err := service.Save(ctx, Check{Name: "shop", Spec: Spec{Kind: "http", Target: "https://example.com"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	page, err := service.SaveStatusPage(ctx, StatusPage{Title: "Status", Checks: []string{check.ID}, Enabled: true, Notices: []Notice{{Title: "Database upgrade", Text: "Sunday 02:00", Level: "maintenance"}, {Title: "Old news", Level: "weird", Resolved: true}}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Notices) != 2 || page.Notices[0].ID == "" || page.Notices[1].Level != "info" {
		t.Fatalf("notices %+v", page.Notices)
	}
	first := page.Notices[0]
	now = now.Add(time.Hour)
	page.Notices[0].Resolved = true
	page, err = service.SaveStatusPage(ctx, page, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, notice := range page.Notices {
		if notice.ID == first.ID && (!notice.At.Equal(first.At) || !notice.UpdatedAt.Equal(now)) {
			t.Fatalf("times %+v", notice)
		}
	}
	page.Notices = append(page.Notices, Notice{Title: "Checkout errors", Level: "incident"})
	if page, err = service.SaveStatusPage(ctx, page, false); err != nil {
		t.Fatal(err)
	}
	html, err := service.RenderStatus(ctx, page.Token)
	if err != nil {
		t.Fatal(err)
	}
	text := string(html)
	if !strings.Contains(text, "故障处理中 · Checkout errors") || !strings.Contains(text, "近 30 天公告") || !strings.Contains(text, "Database upgrade") {
		t.Fatal(text)
	}
	if _, err := service.SaveStatusPage(ctx, StatusPage{Title: "x", Checks: []string{check.ID}, Notices: []Notice{{Title: ""}}}, false); err == nil {
		t.Fatal("empty notice accepted")
	}
}
