package diagnostics

import "testing"

func TestEvaluateSeparatesCriticalFailuresAndWarnings(t *testing.T) {
	report := Evaluate(Inputs{PanelService: true, Database: true, Runtime: true, Frontend: true, APIContract: true, Schema: true, SSE: true, TaskWorker: true, Backup: true, Agent: false, Disk: false, Docker: false, Nginx: false, AIProvider: false})
	if report.Overall != Warning {
		t.Fatalf("overall = %q, want warning", report.Overall)
	}
	seen := map[string]Status{}
	for _, check := range report.Checks {
		seen[check.Name] = check.Status
	}
	if seen["agent"] != Warning || seen["disk"] != Warning || seen["database"] != Healthy {
		t.Fatalf("unexpected statuses: %#v", seen)
	}
	report = Evaluate(Inputs{PanelService: true, Database: false, Runtime: true, Frontend: true, APIContract: true, Schema: true})
	if report.Overall != Failed || report.Checks[2].Status != Failed {
		t.Fatalf("database failure did not fail report: %#v", report)
	}
}
