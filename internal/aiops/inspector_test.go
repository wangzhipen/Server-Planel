package aiops

import (
	"testing"
	"time"
)

func TestInspectProducesDeterministicReadOnlyFindings(t *testing.T) {
	report := Inspect(Snapshot{CPUUsage: 95, MemoryUsage: 92, DiskUsage: 91, DockerInstalled: true, DockerHealthy: false, DatabaseHealthy: true, WebsiteHealthy: true, CapturedAt: time.Unix(10, 0)})
	if report.Score >= 70 || report.Status != "critical" || !report.ReadOnly || len(report.Findings) < 3 {
		t.Fatalf("unexpected report: %#v", report)
	}
	if report.Findings[0].Severity != "high" {
		t.Fatalf("high findings must be first: %#v", report.Findings)
	}
}

func TestContextRejectsSensitiveFieldsAndAllowsOperationalWhitelist(t *testing.T) {
	if _, err := BuildContext(map[string]map[string]any{"docker": {"containers": 2, "token": "secret"}}); err != ErrSensitive {
		t.Fatalf("expected sensitive rejection, got %v", err)
	}
	context, err := BuildContext(map[string]map[string]any{"monitoring": {"cpuUsage": 10}, "unknown": {"password": "ignored"}})
	if err != nil || context.Monitoring["cpuUsage"] != 10 || context.ReadOnly != true {
		t.Fatalf("unexpected context: %#v err=%v", context, err)
	}
}

func TestIncidentAnalysisSortsAndRedacts(t *testing.T) {
	incident := AnalyzeIncident([]Observation{{At: time.Unix(2, 0), Component: "docker", Severity: "high", Message: "container stopped"}, {At: time.Unix(1, 0), Component: "logs", Severity: "warn", Message: "token leaked"}})
	if !incident.ReadOnly || !incident.Timeline[0].At.Equal(time.Unix(1, 0)) || incident.Timeline[0].Message != "[REDACTED]" {
		t.Fatalf("unexpected incident: %#v", incident)
	}
}

func TestKnowledgeListFiltersSensitiveLegacyEntries(t *testing.T) {
	store := NewKnowledgeStore()
	store.items = []KnowledgeEntry{
		{ID: "safe", Problem: "disk full", Solution: "remove old logs"},
		{ID: "unsafe", Problem: "token leaked", Solution: "rotate it"},
	}
	items := store.List(10)
	if len(items) != 1 || items[0].ID != "safe" {
		t.Fatalf("sensitive legacy knowledge was exposed: %#v", items)
	}
}
