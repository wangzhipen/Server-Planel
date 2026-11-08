package cronlog

import "testing"

func TestParseHistory(t *testing.T) {
	runs := parseHistory("==sp exit 0 2026-11-08T01:00:00\n==sp start 2026-11-08T02:00:00\noutput\n==sp exit 0 2026-11-08T02:00:42\n==sp skip 2026-11-08T03:00:00\n==sp start 2026-11-08T03:00:00\n==sp exit 124 2026-11-08T03:10:10\n==sp start 2026-11-08T04:00:00\n")
	if len(runs) != 4 {
		t.Fatalf("runs = %+v", runs)
	}
	if runs[0].ExitCode == nil || *runs[0].ExitCode != 0 || runs[0].Seconds == nil || *runs[0].Seconds != 42 {
		t.Fatalf("first = %+v", runs[0])
	}
	if !runs[1].Skipped || runs[1].ExitCode != nil {
		t.Fatalf("skip = %+v", runs[1])
	}
	if *runs[2].ExitCode != 124 || *runs[2].Seconds != 610 {
		t.Fatalf("timeout = %+v", runs[2])
	}
	if runs[3].ExitCode != nil || runs[3].Finished != "" {
		t.Fatalf("running = %+v", runs[3])
	}
}
