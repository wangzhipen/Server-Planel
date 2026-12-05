package aitools

import (
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/alerts"
)

// Audit 2026-12-05: the tool did not offer operator=unusual or a recovery
// duration, and an update reset every field the model left out.
func TestAlertRuleInputUnusualAndRecovery(t *testing.T) {
	input := ruleInput(map[string]any{"name": "负载异常", "targetHost": "h1", "metric": "load_1", "operator": "unusual", "threshold": 3.0, "recoverySeconds": 900.0})
	if input.Operator != alerts.OperatorUnusual || input.RecoveryDurationSeconds != 900 || input.DurationSeconds != 300 {
		t.Fatalf("%+v", input)
	}
	if text := ruleText(input); !strings.Contains(text, "标准差") || !strings.Contains(text, "900") {
		t.Fatal(text)
	}
	if got := ruleInput(map[string]any{"recoveryDurationSeconds": 60.0}); got.RecoveryDurationSeconds != 60 {
		t.Fatalf("alias: %+v", got)
	}
	base := alerts.Rule{ID: "r1", Name: "CPU", HostID: "h1", Metric: "cpu_percent", Operator: ">=", Threshold: 90, Severity: "critical", DurationSeconds: 600, RecoveryDurationSeconds: 300, CooldownSeconds: 3600, ChannelID: "c1", Enabled: false}
	updated := ruleInputOver(map[string]any{"action": "update", "ruleId": "r1", "threshold": 80.0}, &base)
	want := alerts.RuleInput{Name: "CPU", HostID: "h1", Metric: "cpu_percent", Operator: ">=", Threshold: 80, Severity: "critical", DurationSeconds: 600, RecoveryDurationSeconds: 300, CooldownSeconds: 3600, ChannelID: "c1", Enabled: false}
	if updated != want {
		t.Fatalf("update changed more than the threshold:\n got %+v\nwant %+v", updated, want)
	}
}
