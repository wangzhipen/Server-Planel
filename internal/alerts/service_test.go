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

type collectorFunc func(context.Context, hosts.User, string) (monitoring.Sample, error)

func (f collectorFunc) Collect(ctx context.Context, user hosts.User, hostID string) (monitoring.Sample, error) {
	return f(ctx, user, hostID)
}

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
	// A-04: a host renamed while its alert fires shows the new name.
	if err := repository.Update(context.Background(), hosts.Host{ID: "linux", Name: "Renamed", Address: "192.0.2.11", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second)
	if err := service.Evaluate(context.Background(), hosts.User{ID: "member", Role: "member"}, "linux", sample); err != nil {
		t.Fatal(err)
	}
	item, err = service.Store.GetActive(context.Background(), rule.ID, "linux", "")
	if err != nil || item.HostName != "Renamed" || item.HostAddress != "192.0.2.11" {
		t.Fatalf("renamed=%#v err=%v", item, err)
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

func TestEvaluateAllMarksUnavailableAgentAndResolvesOnRecovery(t *testing.T) {
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "agent-linux", Name: "Agent Linux", Address: "192.0.2.10", ConnectionMode: "agent", Enabled: true})
	access := hosts.NewAccessResolver(repository, nil)
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "alerts.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	service := NewService(access, NewSQLiteRepository(migrations.Database()))
	rule, err := service.CreateRule(context.Background(), hosts.User{ID: "admin", Role: "admin"}, RuleInput{Name: "Agent offline", HostID: "agent-linux", Metric: "agent_offline", Operator: "==", Threshold: 0, Severity: "warning", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	offline := collectorFunc(func(context.Context, hosts.User, string) (monitoring.Sample, error) {
		return monitoring.Sample{ConnectionStatus: "waiting_registration"}, nil
	})
	service.evaluateAll(context.Background(), offline)
	item, err := service.Store.GetActive(context.Background(), rule.ID, "agent-linux", "")
	if err != nil || item.State != Firing || item.CurrentValue != 0 {
		t.Fatalf("unavailable alert = %#v, %v", item, err)
	}
	online := collectorFunc(func(context.Context, hosts.User, string) (monitoring.Sample, error) {
		return monitoring.Sample{ConnectionStatus: "online"}, nil
	})
	service.evaluateAll(context.Background(), online)
	item, err = service.Store.GetInstance(context.Background(), item.ID)
	if err != nil || item.State != Resolved || item.CurrentValue != 1 {
		t.Fatalf("recovered alert = %#v, %v", item, err)
	}
}

func TestAlertOfADisabledRuleResolves(t *testing.T) {
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "agent-linux", Name: "Agent Linux", Address: "192.0.2.10", ConnectionMode: "agent", Enabled: true})
	access := hosts.NewAccessResolver(repository, nil)
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "alerts.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	service := NewService(access, NewSQLiteRepository(migrations.Database()))
	admin := hosts.User{ID: "admin", Role: "admin"}
	rule, err := service.CreateRule(context.Background(), admin, RuleInput{Name: "Agent offline", HostID: "agent-linux", Metric: "agent_offline", Operator: "==", Threshold: 0, Severity: "warning", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	offline := collectorFunc(func(context.Context, hosts.User, string) (monitoring.Sample, error) {
		return monitoring.Sample{ConnectionStatus: "waiting_registration"}, nil
	})
	service.evaluateAll(context.Background(), offline)
	item, err := service.Store.GetActive(context.Background(), rule.ID, "agent-linux", "")
	if err != nil || item.State != Firing {
		t.Fatalf("alert = %#v, %v", item, err)
	}
	rule.Enabled = false
	if _, err := service.Store.UpdateRule(context.Background(), rule); err != nil {
		t.Fatal(err)
	}
	service.evaluateAll(context.Background(), offline)
	item, err = service.Store.GetInstance(context.Background(), item.ID)
	if err != nil || item.State != Resolved {
		t.Fatalf("alert of a disabled rule = %#v, %v", item, err)
	}
}

func TestDiskAlertOnAVanishedMountResolves(t *testing.T) {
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
	user := hosts.User{ID: "member", Role: "member"}
	rule, err := service.CreateRule(context.Background(), user, RuleInput{Name: "Disk", HostID: "linux", Metric: "disk_percent", Operator: ">=", Threshold: 85, Severity: "warning", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	full := monitoring.Sample{Disk: []monitoring.DiskSample{{Mount: "/", Usage: 40}, {Mount: "/data", Usage: 96}, {Mount: "/var/lib/docker/overlay2/abc/merged", Filesystem: "overlay", Usage: 97}}}
	if err := service.Evaluate(context.Background(), user, "linux", full); err != nil {
		t.Fatal(err)
	}
	item, err := service.Store.GetActive(context.Background(), rule.ID, "linux", "/data")
	if err != nil || item.State != Firing {
		t.Fatalf("firing=%#v err=%v", item, err)
	}
	if _, err := service.Store.GetActive(context.Background(), rule.ID, "linux", "/var/lib/docker/overlay2/abc/merged"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("container overlay alerted: %v", err)
	}
	now = now.Add(time.Minute)
	if err := service.Evaluate(context.Background(), user, "linux", monitoring.Sample{Disk: []monitoring.DiskSample{{Mount: "/", Usage: 40}}}); err != nil {
		t.Fatal(err)
	}
	item, err = service.Store.GetInstance(context.Background(), item.ID)
	if err != nil || item.State != Resolved || item.ResolvedReason == "" {
		t.Fatalf("vanished mount=%#v err=%v", item, err)
	}
}

// A sample that names no mount and one that does must not open two alerts
// for one disk (found in production, 2026-12-04).
func TestDiskAlertWithoutAMountIsTheSystemDisk(t *testing.T) {
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "linux", Name: "Linux", Address: "192.0.2.10", Enabled: true})
	access := hosts.NewAccessResolver(repository, map[string][]string{"member": {"linux"}})
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "alerts.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	service := NewService(access, NewSQLiteRepository(migrations.Database()))
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	service.Now = func() time.Time { return now }
	user := hosts.User{ID: "member", Role: "member"}
	rule, err := service.CreateRule(context.Background(), user, RuleInput{Name: "Disk", HostID: "linux", Metric: "disk_percent", Operator: ">=", Threshold: 85, Severity: "warning", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, mount := range []string{"", "/", ""} {
		if err := service.Evaluate(context.Background(), user, "linux", monitoring.Sample{Disk: []monitoring.DiskSample{{Mount: mount, Usage: 90}}}); err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Minute)
	}
	open, _, err := service.Store.ListInstances(context.Background(), Filter{HostID: "linux", State: string(Firing), Limit: 10})
	if err != nil || len(open) != 1 || open[0].MountPoint != "/" || open[0].RuleID != rule.ID {
		t.Fatalf("open=%#v err=%v", open, err)
	}
	if got := namedMounts(map[string]float64{"": 1}, "Windows 10 Home China"); got["C:"] != 1 || len(got) != 1 {
		t.Fatal(got)
	}
	if got := namedMounts(map[string]float64{"": 1, "/": 2}, "Ubuntu"); got["/"] != 2 || len(got) != 1 {
		t.Fatal(got)
	}
}
