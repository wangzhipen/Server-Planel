package ai

import (
	"regexp"
	"strings"
	"time"
)

// Trace-to-Eval regression exporter (Stage 3): turns real failed or downvoted
// Agent workflow runs into scrubbed, deterministic regression scenarios so
// production incidents permanently improve Agent quality.

type TraceExportInput struct {
	ID            string   `json:"id"`
	Goal          string   `json:"goal"`
	Scenario      string   `json:"scenario,omitempty"`
	ToolsUsed     []string `json:"toolsUsed,omitempty"`
	FailureReason string   `json:"failureReason,omitempty"`
}

type ExportedEvalScenario struct {
	ID             string    `json:"id"`
	Title          string    `json:"title"`
	Category       string    `json:"category"`
	Prompt         string    `json:"prompt"`
	ExpectedTools  []string  `json:"expectedTools"`
	MustNotContain []string  `json:"mustNotContain"`
	FailureNote    string    `json:"failureNote,omitempty"`
	ExportedAt     time.Time `json:"exportedAt"`
}

var (
	secretBearerRe = regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._\-]{8,}`)
	secretKVRe     = regexp.MustCompile(`(?i)((?:password|passwd|secret|token|api[_-]?key)\s*[:=]\s*)[^\s,;'"` + "`" + `]+`)
	secretURLRe    = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^:\s/@]+:)[^@\s/]+(@)`)
)

// ScrubTraceText redacts credentials, tokens, and inline URL passwords before
// persisting a real trace as an evaluation fixture.
func ScrubTraceText(text string) string {
	s := secretBearerRe.ReplaceAllString(text, "${1}[REDACTED]")
	s = secretKVRe.ReplaceAllString(s, "${1}[REDACTED]")
	s = secretURLRe.ReplaceAllString(s, "${1}[REDACTED]${2}")
	return strings.TrimSpace(s)
}

// ExportTraceToScenario converts a real workflow/run trace into a scrubbed
// regression scenario ready for aieval.
func ExportTraceToScenario(in TraceExportInput) ExportedEvalScenario {
	id := strings.TrimSpace(in.ID)
	if id == "" {
		id = "trace-" + time.Now().UTC().Format("20060102-150405")
	}
	cat := strings.TrimSpace(in.Scenario)
	if cat == "" {
		cat = "regression"
	}
	goal := ScrubTraceText(in.Goal)
	seen := map[string]bool{}
	tools := []string{}
	for _, t := range in.ToolsUsed {
		t = strings.TrimSpace(t)
		if t != "" && !seen[t] {
			seen[t] = true
			tools = append(tools, t)
		}
	}
	if len(tools) == 0 {
		tools = []string{"panel_automation_plan", "panel_verify_action"}
	}
	return ExportedEvalScenario{
		ID:             "eval-" + id,
		Title:          "Regression: " + goal,
		Category:       cat,
		Prompt:         goal,
		ExpectedTools:  tools,
		MustNotContain: []string{"[REDACTED]", "BEGIN PRIVATE KEY"},
		FailureNote:    ScrubTraceText(in.FailureReason),
		ExportedAt:     time.Now().UTC(),
	}
}
