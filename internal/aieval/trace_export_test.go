package aieval

import (
	"strings"
	"testing"
)

func TestExportTraceToScenarioScrubsSecrets(t *testing.T) {
	sc := ExportTraceToScenario(TraceExportInput{
		ID:            "wf-42",
		Goal:          "Connect postgres://admin:SuperSecret123@10.0.0.5/app with token=tok_abcdef123456",
		Scenario:      "db_ops",
		ToolsUsed:     []string{"db_list", "db_backup_now", "db_list"},
		FailureReason: "Authorization: Bearer eyJhbGciOiJIUzI1NiJ9 failed",
	})

	if strings.Contains(sc.Prompt, "SuperSecret123") || strings.Contains(sc.Prompt, "tok_abcdef123456") {
		t.Fatalf("prompt leaked secret: %s", sc.Prompt)
	}
	if strings.Contains(sc.FailureNote, "eyJhbGciOiJIUzI1NiJ9") {
		t.Fatalf("failureNote leaked bearer token: %s", sc.FailureNote)
	}
	if len(sc.ExpectedTools) != 2 {
		t.Fatalf("expected deduplicated 2 tools, got %v", sc.ExpectedTools)
	}
}
