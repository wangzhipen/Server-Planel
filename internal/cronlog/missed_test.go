package cronlog

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func at(text string) time.Time {
	value, err := time.Parse(markerLayout, text)
	if err != nil {
		panic(err)
	}
	return value
}

func TestSchedulePrev(t *testing.T) {
	cases := []struct{ expr, now, want string }{
		{"*/15 * * * *", "2026-11-12T10:07:30", "2026-11-12T10:00:00"},
		{"0 3 * * *", "2026-11-12T02:59:00", "2026-11-11T03:00:00"},
		{"0 3 * * *", "2026-11-12T03:00:00", "2026-11-12T03:00:00"},
		{"30 2 * * 1-5", "2026-11-16T01:00:00", "2026-11-13T02:30:00"}, // Monday morning → Friday
		{"0 0 1 * *", "2026-03-15T12:00:00", "2026-03-01T00:00:00"},
		{"0 4 * * 7", "2026-11-12T00:00:00", "2026-11-08T04:00:00"}, // 7 is Sunday
		{"0 4 * * sun", "2026-11-12T00:00:00", "2026-11-08T04:00:00"},
		{"0 0 1,15 * fri", "2026-11-12T00:00:00", "2026-11-06T00:00:00"}, // either day field
		{"@daily", "2026-11-12T10:00:00", "2026-11-12T00:00:00"},
		{"0 0 29 2 *", "2026-11-12T00:00:00", ""}, // next 29 February is more than 400 days back
		{"5 4 * jan-mar *", "2026-11-12T00:00:00", "2026-03-31T04:05:00"},
	}
	for _, tc := range cases {
		schedule, err := ParseSchedule(tc.expr)
		if err != nil {
			t.Fatalf("%s: %v", tc.expr, err)
		}
		got, ok := schedule.Prev(at(tc.now))
		if tc.want == "" {
			if ok {
				t.Errorf("%s from %s: got %s, want none", tc.expr, tc.now, got)
			}
			continue
		}
		if !ok || !got.Equal(at(tc.want)) {
			t.Errorf("%s from %s: got %s, want %s", tc.expr, tc.now, got, tc.want)
		}
	}
	for _, bad := range []string{"@reboot", "* * * *", "60 * * * *", "* 24 * * *", "*/0 * * * *", "5-1 * * * *", "x * * * *"} {
		if _, err := ParseSchedule(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("must refuse %q", bad)
		}
	}
}

func TestParseSchedules(t *testing.T) {
	output := strings.Join([]string{
		"NOW 2026-11-12T10:20:00",
		"U # a comment",
		"U SHELL=/bin/sh",
		`U 0 3 * * * D="$HOME/.server-panel-cron"; f="$D/backup.log"; run # panel:backup`,
		"U # 0 4 * * * old # panel:paused disabled",
		"U */5 * * * * other-job",
		"U @hourly echo hi # panel:hourly",
		`S */10 * * * * root D=/var/log/server-panel-cron; sync # panel:sync`,
		"noise U 1 2 3 4 5 x # panel:fake",
	}, "\n")
	schedules, now := parseSchedules(output)
	if !now.Equal(at("2026-11-12T10:20:00")) {
		t.Fatalf("now %s", now)
	}
	want := map[string]string{"user:backup": "0 3 * * *", "user:hourly": "@hourly", "system:sync": "*/10 * * * *"}
	if len(schedules) != len(want) {
		t.Fatalf("schedules %v", schedules)
	}
	for key, expr := range want {
		if schedules[key] != expr {
			t.Fatalf("%s: %q in %v", key, schedules[key], schedules)
		}
	}
}

func TestWatcherReportsMissedRuns(t *testing.T) {
	status := "run\tsystem\tsync\t2026-11-12T10:00:01\t0 2026-11-12T10:00:03\t50\t\n"
	schedules := "NOW 2026-11-12T10:05:00\nS */10 * * * * root sync # panel:sync\n"
	service := &Service{Runner: func(_ context.Context, _ string, script string, _ time.Duration) (string, int, error) {
		if strings.Contains(script, "NOW") {
			return schedules, 0, nil
		}
		return status, 0, nil
	}}
	type fired struct {
		key      string
		resolved bool
	}
	var got []fired
	watcher := &Watcher{Service: service, Fire: func(_ context.Context, _ string, key, _, text string, resolved bool) {
		got = append(got, fired{key, resolved})
	}}
	ctx := context.Background()
	check := func(now string) {
		schedules = "NOW " + now + "\nS */10 * * * * root sync # panel:sync\n"
		if err := watcher.Check(ctx, "h1"); err != nil {
			t.Fatal(err)
		}
	}
	// First sight at 10:05: the schedule counts from now on.
	check("2026-11-12T10:05:00")
	// 10:25: the 10:10 run is 15 minutes overdue → missed (once).
	check("2026-11-12T10:25:00")
	check("2026-11-12T10:26:00")
	missed := 0
	for _, item := range got {
		if item.key == "h1:system:sync:missed" && !item.resolved {
			missed++
		}
	}
	if missed != 1 {
		t.Fatalf("missed alerts %+v", got)
	}
	// cron starts it again → resolved.
	status = "run\tsystem\tsync\t2026-11-12T10:30:00\t0 2026-11-12T10:30:02\t60\t\n"
	check("2026-11-12T10:31:00")
	resolved := false
	for _, item := range got {
		resolved = resolved || (item.key == "h1:system:sync:missed" && item.resolved)
	}
	if !resolved {
		t.Fatalf("after the run %+v", got)
	}
	// A locked task that cron starts but skips is not missed.
	status = "run\tsystem\tsync\t2026-11-12T10:30:00\t\t60\t2026-11-12T10:50:00\n"
	before := len(got)
	check("2026-11-12T10:55:00")
	if len(got) != before {
		t.Fatalf("skip counted as missed %+v", got[before:])
	}
}

func TestWatcherIgnoresANewlyEditedSchedule(t *testing.T) {
	// Last ran yesterday on a daily schedule, changed to hourly a moment ago.
	status := "run\tuser\treport\t2026-11-11T03:00:00\t0 2026-11-11T03:00:09\t10\n"
	service := &Service{Runner: func(_ context.Context, _ string, script string, _ time.Duration) (string, int, error) {
		if strings.Contains(script, "NOW") {
			return "NOW 2026-11-12T10:30:00\nU 0 * * * * report # panel:report\n", 0, nil
		}
		return status, 0, nil
	}}
	var missed []string
	watcher := &Watcher{Service: service, Fire: func(_ context.Context, _ string, key, _, _ string, resolved bool) {
		if strings.HasSuffix(key, ":missed") && !resolved {
			missed = append(missed, key)
		}
	}}
	_ = watcher.Check(context.Background(), "h1")
	if len(missed) != 0 {
		t.Fatalf("alerted for a time before the schedule was seen: %v", missed)
	}
}
