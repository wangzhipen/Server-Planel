package alerts

import (
	"context"
	"path/filepath"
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
	if err != nil || len(rules) != 6 {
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
