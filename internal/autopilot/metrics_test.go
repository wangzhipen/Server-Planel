package autopilot

import (
	"context"
	"testing"
	"time"
)

func TestMetricsPickTheCertificateThatMattersMost(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 9, 9, 0, 0, 0, time.UTC)
	certificates := []Certificate{{Domain: "late.example", NotAfter: now.Add(60 * 24 * time.Hour)}, {Domain: "soon.example", NotAfter: now.Add(5 * 24 * time.Hour)}}
	service := &Service{Store: memoryStore{}, Now: func() time.Time { return now }, Sources: Sources{
		Certificates: func(context.Context) []Certificate { return certificates },
		Availability: func(context.Context) (Availability, bool) {
			return Availability{Checks: 2, Percent24: 99.5, Percent7d: 99.9}, true
		},
		Security: func(context.Context) (SecuritySummary, bool) { return SecuritySummary{Score: 90}, true },
	}}
	metrics := service.Metrics(ctx)
	if metrics.Certificate == nil || metrics.Certificate.Domain != "soon.example" || metrics.Certificates != 2 {
		t.Fatalf("certificate=%+v", metrics.Certificate)
	}
	if metrics.Availability == nil || metrics.Availability.Percent24 != 99.5 || metrics.Security.Score != 90 || metrics.Backups != nil {
		t.Fatalf("metrics=%+v", metrics)
	}
	certificates = append(certificates, Certificate{Domain: "broken.example", Failed: true})
	if got := service.Metrics(ctx).Certificate; got == nil || got.Domain != "broken.example" {
		t.Fatalf("a failed certificate comes first: %+v", got)
	}
}

func TestScoreHistoryKeepsOnePointADayForThirtyDays(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	service := &Service{Store: memoryStore{}, Location: time.UTC, Now: func() time.Time { return now }}
	service.recordScore(ctx, 80)
	service.recordScore(ctx, 85)
	if history := service.ScoreHistory(ctx); len(history) != 1 || history[0].Score != 85 || history[0].Date != "2026-10-01" {
		t.Fatalf("history=%+v", history)
	}
	for day := 1; day <= 40; day++ {
		now = now.Add(24 * time.Hour)
		service.recordScore(ctx, day)
	}
	history := service.ScoreHistory(ctx)
	if len(history) != 30 || history[29].Score != 40 || history[0].Score != 11 {
		t.Fatalf("history=%d first=%+v last=%+v", len(history), history[0], history[len(history)-1])
	}
	// The hourly tick records once an hour.
	calls := 0
	service.Sources.Security = nil
	service.Sources.Certificates = func(context.Context) []Certificate { calls++; return nil }
	service.tickScore(ctx)
	service.tickScore(ctx)
	now = now.Add(time.Hour)
	service.tickScore(ctx)
	if calls != 2 {
		t.Fatalf("scored %d times", calls)
	}
}

func TestNamesStayReadable(t *testing.T) {
	service := &Service{Sources: Sources{HostName: func(id string) string {
		if id == "host-1" {
			return "web01"
		}
		return ""
	}}}
	if got := service.hostName("host-1"); got != "web01" {
		t.Fatal(got)
	}
	if got := service.hostName("host-fd2c6c98-d6c3-4fdb-9715-f5586eff0358"); got != "已删除的主机 fd2c6c98" {
		t.Fatal(got)
	}
	if got := shortName("U='https://x'; curl   -sSL\n -o /dev/null -w '%{http_code}' https://example.com/very/long/path", 20); got != "U='https://x'; curl…" {
		t.Fatalf("%q", got)
	}
	if got := shortName("预案 · 校准系统时间", 40); got != "预案 · 校准系统时间" {
		t.Fatal(got)
	}
}
