package agent

import "testing"

func TestServiceStateFromReadsSystemdAndWindows(t *testing.T) {
	for _, item := range []struct{ output, state, sub string }{
		{"● nginx.service - nginx\n   Loaded: loaded\n   Active: active (running) since Mon 2026-10-20 03:00:00 CST; 2s ago\n", "active", "running"},
		{"   Active: failed (Result: exit-code) since …", "failed", "Result:"},
		{"   Active: inactive (dead)", "inactive", "dead"},
		{"Name        : Spooler\nStatus      : Running\n", "active", "running"},
		{"Status      : Stopped", "inactive", "dead"},
		{"nothing here", "", ""},
	} {
		state, sub := serviceStateFrom(item.output)
		if state != item.state || sub != item.sub {
			t.Fatalf("%q => %q %q, want %q %q", item.output, state, sub, item.state, item.sub)
		}
	}
}
