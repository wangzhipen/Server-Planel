package main

import (
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

func TestParseDirectFileRootsKeepsHostScopedAbsoluteValuesForRuntimeValidation(t *testing.T) {
	roots := parseDirectFileRoots("linux=/srv/panel| /var/www ;windows=C:/panel;ignored;linux=/tmp")
	if len(roots["linux"]) != 3 || roots["linux"][0] != "/srv/panel" || roots["linux"][1] != "/var/www" || roots["linux"][2] != "/tmp" {
		t.Fatalf("linux roots = %#v", roots["linux"])
	}
	if len(roots["windows"]) != 1 || roots["windows"][0] != "C:/panel" {
		t.Fatalf("windows roots = %#v", roots["windows"])
	}
}

func TestAITraceLogsOnlyWhatMatters(t *testing.T) {
	for _, event := range []ai.TraceEvent{{Stage: "provider_request", ElapsedMS: 300}, {Stage: "done", ElapsedMS: 2000}, {Stage: "tool_execute", ElapsedMS: 40}} {
		if aiTraceWorthLogging(event) {
			t.Fatalf("routine stage logged: %+v", event)
		}
	}
	for _, event := range []ai.TraceEvent{{Stage: "error"}, {Stage: "provider_retry"}, {Stage: "summary_degraded"}, {Stage: "done", ElapsedMS: 20000}} {
		if !aiTraceWorthLogging(event) {
			t.Fatalf("stage not logged: %+v", event)
		}
	}
}
