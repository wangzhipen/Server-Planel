package cronlog

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestWatcherReportsFailuresAndRecoveries(t *testing.T) {
	output := "run\tsystem\tbackup\t2026-10-26T03:00:00\t1 2026-10-26T03:00:05\t120\n"
	service := &Service{Runner: func(context.Context, string, string, time.Duration) (string, int, error) { return output, 0, nil }}
	type fired struct {
		key      string
		resolved bool
	}
	var got []fired
	watcher := &Watcher{Service: service, Fire: func(_ context.Context, _ string, key, title, _ string, resolved bool) {
		got = append(got, fired{key, resolved})
		if !resolved && !strings.Contains(title, "backup") {
			t.Errorf("title %q", title)
		}
	}}
	ctx := context.Background()
	if err := watcher.Check(ctx, "h1"); err != nil {
		t.Fatal(err)
	}
	_ = watcher.Check(ctx, "h1") // same run: nothing new
	if len(got) != 1 || got[0].resolved || got[0].key != "h1:system:backup" {
		t.Fatalf("after failure %+v", got)
	}
	output = "run\tsystem\tbackup\t2026-10-26T04:00:00\t0 2026-10-26T04:00:03\t140\n"
	_ = watcher.Check(ctx, "h1")
	if len(got) != 2 || !got[1].resolved {
		t.Fatalf("after recovery %+v", got)
	}
}
