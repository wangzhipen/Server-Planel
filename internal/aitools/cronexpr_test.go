package aitools

import (
	"strings"
	"testing"
	"time"
)

func TestCronNextRuns(t *testing.T) {
	now := time.Date(2026, 11, 13, 10, 7, 30, 0, time.UTC) // a Friday
	format := func(runs []time.Time) string {
		parts := make([]string, len(runs))
		for index, run := range runs {
			parts[index] = run.Format("01-02 Mon 15:04")
		}
		return strings.Join(parts, ", ")
	}
	cases := map[string]string{
		"*/15 * * * *":   "11-13 Fri 10:15, 11-13 Fri 10:30, 11-13 Fri 10:45",
		"0 3 * * *":      "11-14 Sat 03:00, 11-15 Sun 03:00, 11-16 Mon 03:00",
		"@daily":         "11-14 Sat 00:00, 11-15 Sun 00:00, 11-16 Mon 00:00",
		"30 2 * * 1-5":   "11-16 Mon 02:30, 11-17 Tue 02:30, 11-18 Wed 02:30",
		"0 0 1 * *":      "12-01 Tue 00:00, 01-01 Fri 00:00, 02-01 Mon 00:00",
		"0 9 * * sun":    "11-15 Sun 09:00, 11-22 Sun 09:00, 11-29 Sun 09:00",
		"0 9 * * 7":      "11-15 Sun 09:00, 11-22 Sun 09:00, 11-29 Sun 09:00",
		"0 12 13 * 1":    "11-13 Fri 12:00, 11-16 Mon 12:00, 11-23 Mon 12:00",
		"0 0 29 feb *":   "02-29 Tue 00:00, 02-29 Sun 00:00, 02-29 Fri 00:00",
		"5,35 8-9 * * *": "11-14 Sat 08:05, 11-14 Sat 08:35, 11-14 Sat 09:05",
	}
	for expression, want := range cases {
		runs, err := cronNextRuns(expression, now, 3)
		if err != nil {
			t.Fatalf("%s: %v", expression, err)
		}
		if got := format(runs); got != want {
			t.Fatalf("%s: got %s, want %s", expression, got, want)
		}
	}
}

func TestCronRejectsBadExpressions(t *testing.T) {
	for _, expression := range []string{"", "* * * *", "61 * * * *", "* 24 * * *", "0 0 0 * *", "*/0 * * * *", "5-1 * * * *", "0 0 30 2 *", "a b c d e", "1,,2 * * * *"} {
		if _, err := cronNextRuns(expression, time.Now(), 3); err == nil {
			t.Fatalf("%q was accepted", expression)
		}
	}
	if _, err := cronNextRuns("@reboot", time.Now(), 3); err != errCronReboot {
		t.Fatalf("@reboot: %v", err)
	}
}
