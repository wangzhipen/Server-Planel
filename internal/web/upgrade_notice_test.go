package web

import (
	"strings"
	"testing"
)

func TestRolledBackSignalNamesBothReleases(t *testing.T) {
	signal := rolledBackSignal("RELEASE=v1.1.0-abc-r300\nPREVIOUS=v1.1.0-def-r299\nAT=2026-11-03T03:00:00Z\n")
	if signal.Source != "panel" || signal.Level != "critical" || signal.Key != "upgrade-rolled-back:v1.1.0-abc-r300" {
		t.Fatalf("unexpected signal %+v", signal)
	}
	for _, want := range []string{"v1.1.0-abc-r300", "v1.1.0-def-r299", "2026-11-03T03:00:00Z"} {
		if !strings.Contains(signal.Text, want) {
			t.Fatalf("text %q misses %q", signal.Text, want)
		}
	}
}
