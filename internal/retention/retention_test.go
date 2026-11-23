package retention

import (
	"strings"
	"testing"
)

func TestRulesKeepWorkInProgressAndFollowSettings(t *testing.T) {
	rules := Rules(Days{TaskLogs: 30, Alerts: 90})
	seen := map[string]Rule{}
	for _, rule := range rules {
		seen[rule.Table] = rule
	}
	if seen["task_logs"].Days != 30 || seen["alert_events"].Days != 90 {
		t.Fatalf("rules ignore the settings: %+v", seen)
	}
	for _, table := range []string{"transfer_tasks", "security_jobs", "k8s_tasks"} {
		if seen[table].Only == "" {
			t.Fatalf("%s must keep unfinished rows", table)
		}
	}
	statement := deleteStatement(seen["security_jobs"])
	for _, want := range []string{"DELETE FROM security_jobs", "started_at < $1", "status <> 'running'", "LIMIT 1000"} {
		if !strings.Contains(statement, want) {
			t.Fatalf("statement %q lacks %q", statement, want)
		}
	}
}
