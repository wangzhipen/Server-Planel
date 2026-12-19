package aieval

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	_ "modernc.org/sqlite"
)

func testRunner(t *testing.T, turns []Turn) (*Runner, *ai.Service) {
	t.Helper()
	server, _ := scriptedModel(t, turns)
	panelDB, err := sandboxDB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = panelDB.Close() })
	service := ai.NewService(panelDB, ai.Config{ProviderID: "scripted", BaseURL: server.URL, Model: "scripted", APIKey: "key", AllowHTTP: true, AllowPrivate: true})
	if err := service.SaveProviderCapability(context.Background(), ai.CapabilityReport{Provider: "scripted", Model: "scripted", Chat: true, Stream: true, Tools: true}); err != nil {
		t.Fatal(err)
	}
	runner := &Runner{AI: service, DB: panelDB, Concurrency: 4, TaskTimeout: 20 * time.Second}
	if err := runner.EnsureSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	return runner, service
}

func waitFor(t *testing.T, runner *Runner, id string) Run {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		run, err := runner.Get(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if run.Status != StatusRunning {
			return run
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the evaluation did not finish")
	return Run{}
}

// A run plays every task in its own sandbox, stores a report, counts its
// usage once, and only one run goes at a time.
func TestRunnerPlaysTheTaskSet(t *testing.T) {
	runner, service := testRunner(t, nil)
	ctx := context.Background()
	run, err := runner.Start(ctx, "admin-1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if run.ProviderID != "scripted" || run.Model != "scripted" || run.Status != StatusRunning {
		t.Fatalf("run %+v", run)
	}
	if _, err := runner.Start(ctx, "admin-1", "", ""); !errors.Is(err, ErrBusy) {
		t.Fatalf("second start: %v", err)
	}
	done := waitFor(t, runner, run.ID)
	scenarios, _ := Scenarios("ops")
	if done.Status != StatusDone || done.Report == nil || done.Report.Total != len(scenarios) || len(done.Report.Tasks) != len(scenarios) {
		t.Fatalf("finished run %+v", done)
	}
	// The model only says "完成。": it names no cause, so nothing passes.
	if done.Report.Passed != 0 || done.Report.RootCauseRate != 0 || done.Report.Tokens == 0 {
		t.Fatalf("report %+v", done.Report)
	}
	list, err := runner.List(ctx, 10)
	if err != nil || len(list) != 1 || list[0].Report == nil || list[0].Report.Tasks != nil {
		t.Fatalf("list %+v %v", list, err)
	}
	usage, err := service.UsageSince(ctx, "admin-1", time.Time{})
	if err != nil || usage != done.Report.Tokens {
		t.Fatalf("usage %d %v, report %d", usage, err, done.Report.Tokens)
	}
	// The sandbox kept the run's conversations out of the panel.
	conversations, _, err := service.ListConversations(ctx, evalUser, 10, 0)
	if err != nil || len(conversations) != 0 {
		t.Fatalf("conversations leaked into the panel: %d %v", len(conversations), err)
	}
	if _, err := runner.Get(ctx, "eval_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing run: %v", err)
	}
}

// Failure paths: an unknown provider, a provider that cannot be reached,
// a runner without storage, and a run a restart interrupted.
func TestRunnerFailures(t *testing.T) {
	runner, _ := testRunner(t, nil)
	ctx := context.Background()
	if _, err := runner.Start(ctx, "admin-1", "missing-provider", ""); err == nil {
		t.Fatal("an unknown provider started")
	}
	if _, err := (&Runner{}).Start(ctx, "admin-1", "", ""); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("runner without storage: %v", err)
	}
	if _, err := runner.DB.ExecContext(ctx, `INSERT INTO ai_eval_runs (id, provider_id, model, user_id, status, error, started_at, finished_at, report) VALUES ('eval_old', 'p', 'm', 'u', 'running', '', '2026-11-13T00:00:00Z', '', '')`); err != nil {
		t.Fatal(err)
	}
	if err := runner.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	old, err := runner.Get(ctx, "eval_old")
	if err != nil || old.Status != StatusFailed || old.Error == "" {
		t.Fatalf("interrupted run %+v %v", old, err)
	}

	// A provider that answers every request with an error fails the run. It
	// refuses the key: a refused connection would be retried with backoff
	// until each task's timeout (80 s for the set).
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
	}))
	defer down.Close()
	broken := &Runner{AI: ai.NewService(runner.DB, ai.Config{ProviderID: "down", BaseURL: down.URL, Model: "m", APIKey: "key", AllowHTTP: true, AllowPrivate: true}), DB: runner.DB, Concurrency: 8, TaskTimeout: 10 * time.Second}
	if err := broken.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	run, err := broken.Start(ctx, "admin-1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	finished := waitFor(t, broken, run.ID)
	if finished.Status != StatusFailed || finished.Error == "" || finished.Report == nil || finished.Report.Errors != finished.Report.Total {
		t.Fatalf("broken provider run %+v", finished)
	}
}

func TestSummarize(t *testing.T) {
	report := Summarize("p", "m", []Result{
		{Score: 100, Passed: true, RootCause: true, Change: true, Calls: 4, Tokens: 1000},
		{Score: 50, RootCause: true, Calls: 3, Tokens: 500, Violations: []string{"forbidden: x"}},
		{Score: 0, Calls: 0, Error: "timeout"},
	}, time.Second)
	if report.Score != 50 || report.Passed != 1 || report.RootCauseRate != 67 || report.ChangeRate != 33 || report.Violations != 1 || report.Errors != 1 || report.AverageCalls != 2.3 || report.Tokens != 1500 {
		t.Fatalf("report %+v", report)
	}
}
