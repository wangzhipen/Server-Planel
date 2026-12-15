package agentclient

import (
	"testing"
	"time"
)

func TestCronMatches(t *testing.T) {
	at := func(value string) time.Time {
		parsed, err := time.Parse("2006-01-02 15:04", value)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	cases := []struct {
		schedule, time string
		want           bool
	}{
		{"* * * * *", "2026-10-16 13:07", true},
		{"*/5 * * * *", "2026-10-16 13:05", true},
		{"*/5 * * * *", "2026-10-16 13:07", false},
		{"0 2 * * *", "2026-10-16 02:00", true},
		{"0 2 * * *", "2026-10-16 03:00", false},
		{"30 8-18/2 * * 1-5", "2026-10-16 10:30", true},  // Friday
		{"30 8-18/2 * * 1-5", "2026-10-17 10:30", false}, // Saturday
		{"0 0 1 * *", "2026-11-01 00:00", true},
		{"0 0 * * 0", "2026-10-18 00:00", true}, // Sunday
		{"0 0 * * 7", "2026-10-18 00:00", true},
		{"0 0 * * sun", "2026-10-18 00:00", true},
		{"0 0 1 jan *", "2026-01-01 00:00", true},
		{"0 0 13 * fri", "2026-10-16 00:00", true}, // day 16 is a Friday: either field matches
		{"15,45 * * * *", "2026-10-16 13:45", true},
		{"5/15 * * * *", "2026-10-16 13:20", true},
		{"bad", "2026-10-16 13:20", false},
		{"61 * * * *", "2026-10-16 13:20", false},
	}
	for _, c := range cases {
		if got := cronMatches(c.schedule, at(c.time)); got != c.want {
			t.Errorf("%q at %s = %v, want %v", c.schedule, c.time, got, c.want)
		}
	}
}
