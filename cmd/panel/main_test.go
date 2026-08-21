package main

import (
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/logcenter"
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

func TestFormatAILogEntryExcludesUntrustedMessage(t *testing.T) {
	entry := logcenter.Entry{
		CreatedAt: time.Date(2026, 8, 21, 12, 0, 0, 0, time.UTC),
		Source:    "agent",
		Level:     "error",
		HostID:    "host-1",
		TaskID:    "task-1",
		Message:   "Authorization: Bearer sensitive-value",
	}
	context := formatAILogEntry(entry)
	if strings.Contains(context, entry.Message) || strings.Contains(context, "sensitive-value") {
		t.Fatalf("AI log context leaked message: %q", context)
	}
	for _, marker := range []string{"source=agent", "level=error", "hostId=host-1", "taskId=task-1"} {
		if !strings.Contains(context, marker) {
			t.Fatalf("AI log context missing %q: %q", marker, context)
		}
	}
}
