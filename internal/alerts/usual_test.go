package alerts

import "testing"

func TestUsualLine(t *testing.T) {
	if got := usualLine(40, 5, 3); got != 55 {
		t.Fatalf("line = %v", got)
	}
	// A flat series still needs a real rise.
	if got := usualLine(2, 0, 3); got != 5 {
		t.Fatalf("flat line = %v", got)
	}
	if got := usualLine(60, 0.5, 2); got != 66 {
		t.Fatalf("narrow line = %v", got)
	}
}

func TestUnusualRulesNeedASensibleSpread(t *testing.T) {
	base := RuleInput{Name: "CPU unusual", HostID: "h1", Metric: "cpu_percent", Operator: OperatorUnusual, Threshold: 3, Severity: "warning"}
	if err := validateRule(base); err != nil {
		t.Fatalf("valid rule refused: %v", err)
	}
	for _, change := range []func(*RuleInput){
		func(input *RuleInput) { input.Threshold = 0.5 },
		func(input *RuleInput) { input.Threshold = 11 },
		func(input *RuleInput) { input.Metric = "agent_offline" },
	} {
		input := base
		change(&input)
		if validateRule(input) == nil {
			t.Fatalf("accepted %+v", input)
		}
	}
}
