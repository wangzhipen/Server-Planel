package alerts

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

func TestRuleLifecyclePendingFiringResolved(t *testing.T) {
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "linux", Name: "Linux", Address: "192.0.2.10", Enabled: true})
	access := hosts.NewAccessResolver(repository, map[string][]string{"member": {"linux"}})
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "alerts.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	service := NewService(access, NewSQLiteRepository(migrations.Database()))
	now := time.Date(2026, 8, 17, 12, 0, 0, 0, time.UTC)
	service.Now = func() time.Time { return now }
	rule, err := service.CreateRule(context.Background(), hosts.User{ID: "member", Role: "member"}, RuleInput{Name: "CPU high", HostID: "linux", Metric: "cpu_percent", Operator: ">=", Threshold: 80, Severity: "critical", DurationSeconds: 10, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	sample := monitoring.Sample{CPU: monitoring.CPUSample{Usage: 90}, CapturedAt: now}
	if err := service.Evaluate(context.Background(), hosts.User{ID: "member", Role: "member"}, "linux", sample); err != nil {
		t.Fatal(err)
	}
	item, err := service.Store.GetActive(context.Background(), rule.ID, "linux", "")
	if err != nil || item.State != Pending {
		t.Fatalf("pending=%#v err=%v", item, err)
	}
	now = now.Add(11 * time.Second)
	if err := service.Evaluate(context.Background(), hosts.User{ID: "member", Role: "member"}, "linux", sample); err != nil {
		t.Fatal(err)
	}
	item, err = service.Store.GetActive(context.Background(), rule.ID, "linux", "")
	if err != nil || item.State != Firing {
		t.Fatalf("firing=%#v err=%v", item, err)
	}
	now = now.Add(time.Second)
	sample.CPU.Usage = 20
	if err := service.Evaluate(context.Background(), hosts.User{ID: "member", Role: "member"}, "linux", sample); err != nil {
		t.Fatal(err)
	}
	item, err = service.Store.GetInstance(context.Background(), item.ID)
	if err != nil || item.State != Resolved {
		t.Fatalf("resolved=%#v err=%v", item, err)
	}
	events, err := service.Store.Events(context.Background(), item.ID)
	if err != nil || len(events) != 3 {
		t.Fatalf("events=%#v err=%v", events, err)
	}
	if _, err := service.CreateRule(context.Background(), hosts.User{ID: "member", Role: "member"}, RuleInput{Name: "Denied", HostID: "other", Metric: "cpu_percent", Operator: ">", Threshold: 1, Severity: "warning"}); !errors.Is(err, hosts.ErrDenied) {
		t.Fatalf("denied rule err=%v", err)
	}
}
