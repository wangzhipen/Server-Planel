package mcp

import "testing"

func TestOrdinaryWordsContainingSkAreNotRedacted(t *testing.T) {
	for _, value := range []string{"disk-1", "task-7f3a", "risk-level", "desk-top"} {
		if got := FilterSensitive(value); got != value {
			t.Fatalf("%q was redacted to %v", value, got)
		}
	}
	if got := FilterSensitive("key sk-abcdefghijklmnopqrstuvwxyz"); got != redacted {
		t.Fatalf("provider key was not redacted: %v", got)
	}
}
