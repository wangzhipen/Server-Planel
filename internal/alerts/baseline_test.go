package alerts

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

func TestBaselineRulesSeedOnceAndFireOnAWindowsDrive(t *testing.T) {
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "win", Name: "Windows", Address: "192.0.2.20", OS: "windows", ConnectionMode: "agent", Enabled: true})
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "alerts.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	service := NewService(hosts.NewAccessResolver(repository, nil), NewSQLiteRepository(migrations.Database()))
	seen := map[string]bool{}
	service.FirstSeen = func(_ context.Context, hostID string) bool {
		first := !seen[hostID]
		seen[hostID] = true
		return first
	}
	collector := collectorFunc(func(context.Context, hosts.User, string) (monitoring.Sample, error) {
		return monitoring.Sample{ConnectionStatus: "online", Disk: []monitoring.DiskSample{{Mount: "C:", Usage: 97}}}, nil
	})
	service.evaluateAll(context.Background(), collector)
	rules, err := service.Store.ListRules(context.Background(), "win")
	if err != nil || len(rules) != 7 {
		t.Fatalf("baseline rules = %d, %v", len(rules), err)
	}
	// Load has no fixed line that suits every core count: each host is
	// measured against its own usual week.
	load := false
	for _, rule := range rules {
		if rule.Metric == "load_1" {
			load = rule.Operator == OperatorUnusual && rule.Threshold == 3 && rule.Enabled
		}
	}
	if !load {
		t.Fatalf("no unusual-load baseline rule: %+v", rules)
	}
	for _, rule := range rules {
		if err := service.Store.DeleteRule(context.Background(), rule.ID); err != nil {
			t.Fatal(err)
		}
	}
	// A restart forgets the in-memory mark; FirstSeen still says "seen", so
	// rules the user deleted are not recreated.
	service.baselineDone = nil
	service.evaluateAll(context.Background(), collector)
	if rules, _ := service.Store.ListRules(context.Background(), "win"); len(rules) != 0 {
		t.Fatalf("deleted baseline rules came back: %d", len(rules))
	}
}

func TestBaselineAgentRuleTreatsZeroAsOffline(t *testing.T) {
	for _, rule := range baselineRules(hosts.Host{ID: "h", ConnectionMode: "agent"}) {
		if rule.Metric == "agent_offline" && (!compare(rule.Operator, 0, rule.Threshold) || compare(rule.Operator, 1, rule.Threshold)) {
			t.Fatalf("agent rule %s %v does not fire on 0 only", rule.Operator, rule.Threshold)
		}
		if err := validateRule(rule); err != nil {
			t.Fatalf("baseline rule %q invalid: %v", rule.Name, err)
		}
	}
}

// Without Prometheus history an unusual-load rule stays quiet instead of
// comparing raw load with "3".
func TestUnusualRuleNeverFiresOnARawSample(t *testing.T) {
	if compare(OperatorUnusual, 50, 3) {
		t.Fatal("unusual compared as a plain threshold")
	}
}

// A host seeded before the disk health rule existed gets it once; deleting
// it afterwards sticks, and a host with its own such rule is left alone.
func TestDiskHealthRuleIsAddedOnceToOlderHosts(t *testing.T) {
	repository := hosts.NewMemoryRepository(
		hosts.Host{ID: "old", Name: "Old", Address: "192.0.2.21", OS: "linux", ConnectionMode: "agent", Enabled: true},
		hosts.Host{ID: "own", Name: "Own", Address: "192.0.2.22", OS: "linux", ConnectionMode: "agent", Enabled: true},
	)
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "alerts.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	service := NewService(hosts.NewAccessResolver(repository, nil), NewSQLiteRepository(migrations.Database()))
	// Both hosts were seen by an older panel. evaluateAll checks hosts in
	// parallel, so the fake store is locked like the real one.
	seen := map[string]bool{"old": true, "own": true}
	var seenMu sync.Mutex
	service.FirstSeen = func(_ context.Context, key string) bool {
		seenMu.Lock()
		defer seenMu.Unlock()
		first := !seen[key]
		seen[key] = true
		return first
	}
	ctx := context.Background()
	admin := hosts.User{ID: "a", Role: "admin"}
	if _, err := service.CreateRule(ctx, admin, RuleInput{HostID: "own", Name: "我的 SMART", Metric: "disk_health_problems", Operator: ">=", Threshold: 2, Severity: "warning", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	collector := collectorFunc(func(context.Context, hosts.User, string) (monitoring.Sample, error) {
		return monitoring.Sample{ConnectionStatus: "online"}, nil
	})
	service.evaluateAll(ctx, collector)
	count := func(hostID string) int {
		rules, _ := service.Store.ListRules(ctx, hostID)
		n := 0
		for _, rule := range rules {
			if rule.Metric == "disk_health_problems" {
				n++
			}
		}
		return n
	}
	if count("old") != 1 || count("own") != 1 {
		t.Fatalf("disk health rules old=%d own=%d", count("old"), count("own"))
	}
	rules, _ := service.Store.ListRules(ctx, "old")
	for _, rule := range rules {
		_ = service.Store.DeleteRule(ctx, rule.ID)
	}
	service.baselineDone = nil
	service.evaluateAll(ctx, collector)
	if count("old") != 0 {
		t.Fatal("deleted disk health rule came back")
	}
}

func TestDiskHealthAlertsPerFailingDisk(t *testing.T) {
	sample := monitoring.Sample{DiskHealth: []monitoring.DiskHealth{{Device: "/dev/sda", Passed: true}, {Device: "/dev/sdb", Passed: true, Pending: 8}}}
	values := metricValues("disk_health_problems", sample)
	if values["/dev/sda"] != 0 || values["/dev/sdb"] != 1 || len(values) != 2 {
		t.Fatalf("values = %v", values)
	}
	if !compare(diskHealthRule.Operator, values["/dev/sdb"], diskHealthRule.Threshold) || compare(diskHealthRule.Operator, values["/dev/sda"], diskHealthRule.Threshold) {
		t.Fatal("rule does not separate the failing disk")
	}
	if err := validateRule(RuleInput{HostID: "h", Name: diskHealthRule.Name, Metric: diskHealthRule.Metric, Operator: diskHealthRule.Operator, Threshold: 1, Severity: diskHealthRule.Severity}); err != nil {
		t.Fatal(err)
	}
}
