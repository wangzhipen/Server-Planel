package trial

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/healthwatch"
	_ "modernc.org/sqlite"
)

// fakeConfig is a config file whose content the test can change.
type fakeConfig struct {
	mu       sync.Mutex
	content  map[string]string
	cuts     bool
	failNext bool
}

func (f *fakeConfig) Kind() string { return "nginx_site" }
func (f *fakeConfig) Capture(_ context.Context, target Target) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return "saved:" + f.content[target.Object], nil
}
func (f *fakeConfig) Restore(_ context.Context, target Target, ref string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failNext {
		return errors.New("disk full")
	}
	f.content[target.Object] = strings.TrimPrefix(ref, "saved:")
	return nil
}
func (f *fakeConfig) Signals(target Target, _ string) healthwatch.Spec {
	return healthwatch.Spec{Target: healthwatch.Target{Kind: "site", HostID: target.HostID, Object: target.Object}, Signals: []healthwatch.Signal{healthwatch.ErrorRatio(target.Object)}}
}
func (f *fakeConfig) CutsConnection() bool { return f.cuts }

// fakeReader returns the 5xx share: 0.1 % before the change, then whatever
// after is set to (nil means no data).
type fakeReader struct {
	mu    sync.Mutex
	after []float64
	err   error
}

func (r *fakeReader) Read(_ context.Context, _ healthwatch.Target, _ healthwatch.Signal, from, to time.Time) ([]healthwatch.Sample, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return nil, r.err
	}
	if to.Sub(from) >= 30*time.Minute {
		return []healthwatch.Sample{{At: from, Value: 0.1}, {At: to, Value: 0.1}}, nil
	}
	out := []healthwatch.Sample{}
	for index, value := range r.after {
		out = append(out, healthwatch.Sample{At: from.Add(time.Duration(index) * time.Minute), Value: value})
	}
	return out, nil
}

type harness struct {
	service *Service
	config  *fakeConfig
	reader  *fakeReader
	now     time.Time
	online  bool
	changes []State
}

func newHarness(store Store) *harness {
	h := &harness{config: &fakeConfig{content: map[string]string{"example.com": "good"}}, reader: &fakeReader{}, now: time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC), online: true}
	registry := &Registry{}
	registry.Register(h.config)
	h.service = &Service{Store: store, Registry: registry, Reader: h.reader,
		Online:  func(context.Context, string) bool { return h.online },
		Now:     func() time.Time { return h.now },
		Changed: func(_ context.Context, trial Trial) { h.changes = append(h.changes, trial.State) },
	}
	return h
}

func (h *harness) begin(t *testing.T) Trial {
	t.Helper()
	trial, err := h.service.Start(context.Background(), Begin{Kind: "nginx_site", Target: Target{HostID: "h1", Object: "example.com"}, ActorID: "u1"})
	if err != nil {
		t.Fatal(err)
	}
	h.config.content["example.com"] = "broken upstream"
	return trial
}

func (h *harness) state(t *testing.T, id string) Trial {
	t.Helper()
	trial, err := h.service.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return trial
}

func TestWorseRevertsBeforeTheEnd(t *testing.T) {
	h := newHarness(&MemoryStore{})
	trial := h.begin(t)
	h.reader.after = []float64{12, 25}
	h.now = h.now.Add(3 * time.Minute)
	if err := h.service.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := h.state(t, trial.ID)
	if got.State != Reverted || h.config.content["example.com"] != "good" {
		t.Fatalf("state %s, content %q", got.State, h.config.content["example.com"])
	}
	if !strings.Contains(got.VerdictReason, "已自动退回") || got.DecidedBy != "system" {
		t.Fatalf("reason %q by %q", got.VerdictReason, got.DecidedBy)
	}
}

func TestSteadyIsKeptOnlyAtTheEnd(t *testing.T) {
	h := newHarness(&MemoryStore{})
	trial := h.begin(t)
	h.reader.after = []float64{0.1, 0.2}
	h.now = h.now.Add(5 * time.Minute)
	_ = h.service.Tick(context.Background())
	if got := h.state(t, trial.ID); got.State != Watching || got.VerdictReason == "" {
		t.Fatalf("mid-trial %+v", got)
	}
	h.now = h.now.Add(5 * time.Minute)
	_ = h.service.Tick(context.Background())
	if got := h.state(t, trial.ID); got.State != Kept || h.config.content["example.com"] != "broken upstream" {
		t.Fatalf("end %s", got.State)
	}
}

func TestNoDataAtTheEndWaitsForAPerson(t *testing.T) {
	h := newHarness(&MemoryStore{})
	trial := h.begin(t)
	h.now = h.now.Add(11 * time.Minute)
	_ = h.service.Tick(context.Background())
	if got := h.state(t, trial.ID); got.State != Undecided {
		t.Fatalf("state %s", got.State)
	}
}

func TestOfflineHostIsUndecidedNotKept(t *testing.T) {
	h := newHarness(&MemoryStore{})
	trial := h.begin(t)
	h.online = false
	h.now = h.now.Add(4 * time.Minute)
	_ = h.service.Tick(context.Background())
	if got := h.state(t, trial.ID); got.State != Watching {
		t.Fatalf("mid-trial offline %s", got.State)
	}
	h.now = h.now.Add(10 * time.Minute)
	_ = h.service.Tick(context.Background())
	got := h.state(t, trial.ID)
	if got.State != Undecided || !strings.Contains(got.VerdictReason, "离线") {
		t.Fatalf("state %s %q", got.State, got.VerdictReason)
	}
	// Back online: one-click revert.
	h.online = true
	if got, err := h.service.Revert(context.Background(), trial.ID, "u1"); err != nil || got.State != Reverted {
		t.Fatalf("revert %v %s", err, got.State)
	}
}

func TestOneTrialPerObject(t *testing.T) {
	h := newHarness(&MemoryStore{})
	trial := h.begin(t)
	if _, err := h.service.Start(context.Background(), Begin{Kind: "nginx_site", Target: Target{HostID: "h1", Object: "example.com"}}); !errors.Is(err, ErrBusy) {
		t.Fatalf("second trial: %v", err)
	}
	if _, ok := h.service.ActiveFor(context.Background(), "nginx_site", Target{HostID: "h1", Object: "example.com"}); !ok {
		t.Fatal("ActiveFor missed the open trial")
	}
	if _, err := h.service.Keep(context.Background(), trial.ID, "u1"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.service.Start(context.Background(), Begin{Kind: "nginx_site", Target: Target{HostID: "h1", Object: "example.com"}}); err != nil {
		t.Fatalf("after keeping: %v", err)
	}
}

func TestRefusals(t *testing.T) {
	h := newHarness(&MemoryStore{})
	if _, err := h.service.Start(context.Background(), Begin{Kind: "nope"}); !errors.Is(err, ErrUnknownKind) {
		t.Fatalf("unknown kind: %v", err)
	}
	h.config.cuts = true
	if _, err := h.service.Start(context.Background(), Begin{Kind: "nginx_site", Target: Target{HostID: "h1", Object: "x"}}); !errors.Is(err, ErrHostSide) {
		t.Fatalf("host side: %v", err)
	}
}

func TestFailedRevertIsRecorded(t *testing.T) {
	h := newHarness(&MemoryStore{})
	trial := h.begin(t)
	h.config.failNext = true
	got, err := h.service.Revert(context.Background(), trial.ID, "u1")
	if err == nil || got.State != RevertFailed || !strings.Contains(got.VerdictReason, "disk full") {
		t.Fatalf("got %v %s %q", err, got.State, got.VerdictReason)
	}
	if !got.State.Open() {
		t.Fatal("a failed revert must stay open")
	}
}

// A restart is a new Service over the same database: the trial carries on
// and is judged on time.
func TestTrialSurvivesRestart(t *testing.T) {
	db, err := sql.Open("sqlite", "file:"+t.TempDir()+"/trials.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	first := newHarness(NewSQLStore(db))
	trial := first.begin(t)

	second := newHarness(NewSQLStore(db))
	second.config = first.config
	second.service.Registry = first.service.Registry
	second.now = first.now.Add(4 * time.Minute)
	second.reader.after = []float64{20, 30}
	if err := second.service.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := second.state(t, trial.ID)
	if got.State != Reverted || got.Spec.Window != 10*time.Minute || got.RestoreRef != "saved:good" {
		t.Fatalf("after restart %+v", got)
	}
	list, err := second.service.List(context.Background(), Filter{HostID: "h1"})
	if err != nil || len(list) != 1 || list[0].DecidedAt == nil {
		t.Fatalf("list %v %+v", err, list)
	}
	if open, _ := second.service.List(context.Background(), Filter{Open: true}); len(open) != 0 {
		t.Fatalf("open %+v", open)
	}
}

func TestHostTimedChangesAreRecordedFinished(t *testing.T) {
	h := newHarness(&MemoryStore{})
	kept, err := h.service.Record(context.Background(), "h1", "firewall v3", true, "确认成功", "confirmed")
	if err != nil || kept.State != Kept || kept.Kind != KindHostTimed || kept.DecidedAt == nil {
		t.Fatalf("kept %+v %v", kept, err)
	}
	back, _ := h.service.Record(context.Background(), "h1", "firewall v4", false, "主机已恢复", "restored")
	if back.State != Reverted || len(h.changes) != 2 {
		t.Fatalf("reverted %+v changes %v", back, h.changes)
	}
	// The host timed it; the panel cannot revert it through a trial.
	if _, err := h.service.Revert(context.Background(), kept.ID, "u1"); !errors.Is(err, ErrHostSide) {
		t.Fatalf("revert host-timed: %v", err)
	}
	if open, _ := h.service.List(context.Background(), Filter{Open: true}); len(open) != 0 {
		t.Fatalf("host-timed trials are never open: %+v", open)
	}
}
