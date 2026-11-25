package hosts

import "testing"

func TestParseGrantTimeHandlesPostgresTwoDigitOffset(t *testing.T) {
	for _, sample := range []string{
		"2026-11-25 12:00:00+00",
		"2026-11-25 12:00:00.123456+00",
		"2026-11-25 12:00:00+08:00",
		"2026-11-25T12:00:00Z",
	} {
		parsed, ok := parseGrantTime(sample)
		if !ok || parsed.IsZero() {
			t.Fatalf("failed to parse grant timestamp %q", sample)
		}
	}
}
