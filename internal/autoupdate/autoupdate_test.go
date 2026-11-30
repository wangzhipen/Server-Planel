package autoupdate

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestSlot(t *testing.T) {
	policy := Policy{At: "23:30", Days: []int{6}} // Saturday
	at := func(day, hour, minute int) time.Time {
		return time.Date(2026, 11, day, hour, minute, 0, 0, time.UTC)
	}
	for _, c := range []struct {
		now time.Time
		due bool
	}{
		{at(28, 23, 29), false}, {at(28, 23, 30), true},
		{at(29, 1, 29), true}, // past midnight the window still belongs to Saturday
		{at(29, 1, 30), false}, {at(29, 23, 40), false},
	} {
		start, due := policy.Slot(c.now)
		if due != c.due || due && !start.Equal(at(28, 23, 30)) {
			t.Errorf("%s: %v %v", c.now, start, due)
		}
	}
}

func TestNormalize(t *testing.T) {
	policy, err := Policy{Days: []int{6, 0, 6}, Exclude: []string{" docker* ", "", "docker*"}}.Normalize()
	if err != nil || policy.At != "03:30" || len(policy.Days) != 2 || policy.Days[0] != 0 || len(policy.Exclude) != 1 {
		t.Fatalf("%+v %v", policy, err)
	}
	for _, bad := range []Policy{{At: "25:00"}, {Days: []int{7}}, {Exclude: []string{"a; rm -rf /"}}, {Exclude: []string{"*"}}, {Exclude: []string{"a*b"}}, {Exclude: []string{"-y"}}} {
		if _, err := bad.Normalize(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v accepted", bad)
		}
	}
}

func TestLaunchFitsTheHostChannel(t *testing.T) {
	script := launchScript(runID("h", "s"), Policy{Exclude: []string{strings.Repeat("x", 500)}})
	if len(script) > 7800 || strings.Contains(script, "\t") {
		t.Fatalf("%d bytes", len(script))
	}
}

type host struct {
	starts, kept int
	down, lost   bool
	poll, reboot string
}

func (h *host) exec(_ context.Context, _, script string, _ time.Duration) (string, error) {
	if h.down {
		return "", errors.New("offline")
	}
	switch {
	case strings.Contains(script, "__STARTED__"):
		h.starts++
		if h.lost {
			return "", errors.New("connection lost")
		}
		return "\n__STARTED__\n", nil
	case strings.Contains(script, "__POLL__"):
		return "\n__POLL__\n" + h.poll, nil
	}
	return h.reboot, nil
}

func newEngine(t *testing.T) (*Engine, *host, *time.Time, *[]Run) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	h := &host{}
	now := time.Date(2026, 11, 29, 3, 0, 0, 0, time.UTC)
	ended := []Run{}
	engine := &Engine{Store: NewStore(db), Exec: h.exec, Now: func() time.Time { return now }, Ended: func(run Run) { ended = append(ended, run) }}
	engine.Began = func(string, bool) { h.kept++ }
	if _, err = engine.Store.SavePolicy(context.Background(), Policy{HostID: "h1", Enabled: true, At: "03:30", SecurityOnly: true}); err != nil {
		t.Fatal(err)
	}
	return engine, h, &now, &ended
}

func TestEngineRunsOncePerSlot(t *testing.T) {
	engine, h, now, ended := newEngine(t)
	ctx := context.Background()
	engine.Tick(ctx)
	if h.starts != 0 {
		t.Fatal("started too early")
	}
	*now = now.Add(31 * time.Minute)
	engine.Tick(ctx)
	*now = now.Add(2 * time.Minute)
	engine.Tick(ctx)
	if h.starts != 1 || len(*ended) != 0 || h.kept != 2 {
		t.Fatalf("%d starts, %v", h.starts, *ended)
	}
	if _, err := engine.RunNow(ctx, "h1"); !errors.Is(err, ErrBusy) {
		t.Fatalf("a second run beside it: %v", err)
	}
	h.poll = "__EXIT__ 0\nCHANGED openssl 3.0.1 3.0.2\nBROKEN nginx.service\nRB\n__LOG__\nbla\nBROKEN not.service\n__END__\n"
	engine.Tick(ctx)
	engine.Tick(ctx)
	if h.starts != 1 || len(*ended) != 1 {
		t.Fatalf("%d starts, %v", h.starts, *ended)
	}
	run := (*ended)[0]
	if run.State != StateDone || len(run.Changes) != 1 || run.Changes[0].To != "3.0.2" || len(run.BrokenServices) != 1 || !run.RebootRequired || run.FinishedAt == nil {
		t.Fatalf("%+v", run)
	}
	// A restart later is noticed.
	done := ""
	engine.RebootDone = func(hostID string) { done = hostID }
	h.reboot = "\n__NO_REBOOT__\n"
	*now = now.Add(3 * time.Hour)
	engine.Tick(ctx)
	if done != "h1" {
		t.Fatal("the reboot went unnoticed")
	}
}

func TestEngineRetriesWhileTheHostIsDownAndReportsAMiss(t *testing.T) {
	engine, h, now, ended := newEngine(t)
	ctx := context.Background()
	h.down = true
	*now = now.Add(40 * time.Minute)
	engine.Tick(ctx)
	if runs, _ := engine.Store.Runs(ctx, "h1"); len(runs) != 0 {
		t.Fatalf("%+v", runs)
	}
	*now = now.Add(109 * time.Minute) // 05:29
	engine.Tick(ctx)
	if len(*ended) != 1 || (*ended)[0].State != StateMissed || (*ended)[0].Error != "offline" {
		t.Fatalf("%+v", *ended)
	}
	h.down = false
	engine.Tick(ctx)
	if h.starts != 0 {
		t.Fatal("a missed slot was started")
	}
}

func TestEngineAsksAgainAfterALostAnswer(t *testing.T) {
	engine, h, now, _ := newEngine(t)
	h.lost = true
	*now = now.Add(31 * time.Minute)
	engine.Tick(context.Background())
	h.lost = false
	engine.Tick(context.Background())
	runs, _ := engine.Store.Runs(context.Background(), "h1")
	if h.starts != 2 || len(runs) != 1 || runs[0].ID != runID("h1", "2026-11-29T03:30:00Z") {
		t.Fatalf("%d %+v", h.starts, runs)
	}
}

func TestEngineFollowsASlowRun(t *testing.T) {
	engine, h, now, ended := newEngine(t)
	ctx := context.Background()
	*now = now.Add(31 * time.Minute)
	engine.Tick(ctx)
	h.poll = "__POLL__\n"
	*now = now.Add(3 * time.Hour)
	engine.Tick(ctx)
	if len(*ended) != 0 {
		t.Fatalf("a run still going was ended: %+v", *ended)
	}
	*now = now.Add(4 * time.Hour)
	engine.Tick(ctx)
	if len(*ended) != 1 || !strings.Contains((*ended)[0].Error, "6 小时") {
		t.Fatalf("%+v", *ended)
	}
}

func TestEngineEndsLostAndFailedRuns(t *testing.T) {
	for reply, want := range map[string]string{
		"__LOST__\n": "中断", "__NONE__\n": "中断",
		"__EXIT__ 1\nFAILED apt-get update 失败\n__LOG__\nE: no network\n__END__\n": "apt-get update",
	} {
		engine, h, now, ended := newEngine(t)
		*now = now.Add(31 * time.Minute)
		engine.Tick(context.Background())
		h.poll = reply
		*now = now.Add(2 * time.Minute)
		engine.Tick(context.Background())
		if len(*ended) != 1 || (*ended)[0].State != StateFailed || !strings.Contains((*ended)[0].Error, want) {
			t.Errorf("%q: %+v", reply, *ended)
		}
	}
}
