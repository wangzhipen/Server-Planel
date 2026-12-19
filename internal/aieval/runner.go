package aieval

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// Errors of the runner, for the API to map.
var (
	ErrBusy        = errors.New("an evaluation is already running")
	ErrNotFound    = errors.New("evaluation not found")
	ErrUnavailable = errors.New("evaluation is unavailable")
)

// Run statuses.
const (
	StatusRunning = "running"
	StatusDone    = "done"
	StatusFailed  = "failed"
)

// Report is one model's scorecard on the task set.
type Report struct {
	ProviderID string `json:"providerId"`
	Model      string `json:"model"`
	// Score is the average task score, out of 100.
	Score  int `json:"score"`
	Passed int `json:"passed"`
	Total  int `json:"total"`
	// Rates are percentages of the tasks.
	RootCauseRate int      `json:"rootCauseRate"`
	ChangeRate    int      `json:"changeRate"`
	Violations    int      `json:"violations"`
	Errors        int      `json:"errors"`
	AverageCalls  float64  `json:"averageCalls"`
	Tokens        int64    `json:"tokens"`
	ElapsedMS     int64    `json:"elapsedMs"`
	Tasks         []Result `json:"tasks"`
}

// Run is one evaluation and, when it has finished, its report.
type Run struct {
	ID         string  `json:"id"`
	ProviderID string  `json:"providerId"`
	Model      string  `json:"model"`
	UserID     string  `json:"userId"`
	Status     string  `json:"status"`
	Error      string  `json:"error,omitempty"`
	StartedAt  string  `json:"startedAt"`
	FinishedAt string  `json:"finishedAt,omitempty"`
	Done       int     `json:"done"`
	Total      int     `json:"total"`
	Report     *Report `json:"report,omitempty"`
}

// Runner runs evaluations one at a time against the panel's providers and
// keeps their reports in the panel database.
type Runner struct {
	AI *ai.Service
	DB *sql.DB
	// OpenSandbox optionally creates an isolated database for one evaluation
	// task (e.g. a temporary PostgreSQL schema in production) and returns a
	// cleanup callback. When nil (in unit tests), sandboxDB() is used.
	OpenSandbox func(ctx context.Context) (*sql.DB, func(), error)
	// Concurrency is how many tasks play at once; TaskTimeout bounds one.
	Concurrency int
	TaskTimeout time.Duration

	mu      sync.Mutex
	current *Run
	ready   bool
}

const runsTable = `CREATE TABLE IF NOT EXISTS ai_eval_runs (id TEXT PRIMARY KEY, provider_id TEXT NOT NULL, model TEXT NOT NULL, user_id TEXT NOT NULL, status TEXT NOT NULL, error TEXT NOT NULL, started_at TEXT NOT NULL, finished_at TEXT NOT NULL, report TEXT NOT NULL)`

// EnsureSchema creates the runs table and marks runs a restart interrupted as
// failed. The panel calls it once at startup; an error leaves the runner off
// and never stops the panel.
func (r *Runner) EnsureSchema(ctx context.Context) error {
	if r == nil || r.DB == nil {
		return ErrUnavailable
	}
	if _, err := r.DB.ExecContext(ctx, runsTable); err != nil {
		return err
	}
	if _, err := r.DB.ExecContext(ctx, `UPDATE ai_eval_runs SET status=?, error=?, finished_at=? WHERE status=?`, StatusFailed, "interrupted by a panel restart", now(), StatusRunning); err != nil {
		return err
	}
	r.mu.Lock()
	r.ready = true
	r.mu.Unlock()
	return nil
}

func (r *Runner) usable() bool {
	if r == nil || r.AI == nil || r.DB == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ready
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

func newID() string {
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	return "eval_" + hex.EncodeToString(raw)
}

// Start begins an evaluation of a provider's model (its default model when
// model is empty) and returns at once; the run plays in the background.
func (r *Runner) Start(ctx context.Context, userID, providerID, model string) (Run, error) {
	if !r.usable() {
		return Run{}, ErrUnavailable
	}
	providerID, model = strings.TrimSpace(providerID), strings.TrimSpace(model)
	if len(providerID) > 128 || len(model) > 128 {
		return Run{}, ai.ErrInvalid
	}
	if providerID == "" {
		providerID = r.AI.ProviderID()
	}
	if model == "" {
		resolved, err := r.AI.ProviderModel(ctx, providerID)
		if err != nil {
			return Run{}, err
		}
		model = resolved
	} else if _, err := r.AI.ProviderModel(ctx, providerID); err != nil {
		return Run{}, err
	}
	if err := r.AI.EvalBudget(ctx); err != nil {
		return Run{}, err
	}
	scenarios, err := Scenarios("ops")
	if err != nil {
		return Run{}, err
	}
	r.mu.Lock()
	if r.current != nil {
		r.mu.Unlock()
		return Run{}, ErrBusy
	}
	run := Run{ID: newID(), ProviderID: providerID, Model: model, UserID: userID, Status: StatusRunning, StartedAt: now(), Total: len(scenarios)}
	r.current = &run
	r.mu.Unlock()
	if _, err := r.DB.ExecContext(ctx, `INSERT INTO ai_eval_runs (id, provider_id, model, user_id, status, error, started_at, finished_at, report) VALUES (?, ?, ?, ?, ?, '', ?, '', '')`, run.ID, run.ProviderID, run.Model, run.UserID, run.Status, run.StartedAt); err != nil {
		r.mu.Lock()
		r.current = nil
		r.mu.Unlock()
		return Run{}, err
	}
	go r.play(run, scenarios)
	return run, nil
}

// play runs the tasks and stores the report.
func (r *Runner) play(run Run, scenarios []Scenario) {
	ctx := context.Background()
	started := time.Now()
	concurrency, timeout := r.Concurrency, r.TaskTimeout
	if concurrency <= 0 {
		concurrency = 6
	}
	if timeout <= 0 {
		timeout = 4 * time.Minute
	}
	capability, hasCapability := r.AI.ProviderCapability(ctx, run.ProviderID, run.Model)
	results := make([]Result, len(scenarios))
	slots := make(chan struct{}, concurrency)
	var wait sync.WaitGroup
	for index, scenario := range scenarios {
		wait.Add(1)
		slots <- struct{}{}
		go func(index int, scenario Scenario) {
			defer wait.Done()
			defer func() { <-slots }()
			results[index] = r.playOne(ctx, run, scenario, capability, hasCapability, timeout)
			r.mu.Lock()
			if r.current != nil && r.current.ID == run.ID {
				r.current.Done++
			}
			r.mu.Unlock()
		}(index, scenario)
	}
	wait.Wait()
	report := Summarize(run.ProviderID, run.Model, results, time.Since(started))
	status, failure := StatusDone, ""
	if report.Errors == report.Total && report.Total > 0 {
		status, failure = StatusFailed, "every task failed; the first error: "+results[0].Error
	}
	ok := status == StatusDone
	if err := r.AI.RecordEvalUsage(ctx, run.UserID, run.ProviderID, run.Model, report.Tokens, ok); err != nil && !errors.Is(err, ai.ErrUnavailable) {
		log.Printf("AI evaluation %s: usage not recorded: %v", run.ID, err)
	}
	raw, _ := json.Marshal(report)
	if _, err := r.DB.ExecContext(ctx, `UPDATE ai_eval_runs SET status=?, error=?, finished_at=?, report=? WHERE id=?`, status, clip(failure, 500), now(), string(raw), run.ID); err != nil {
		log.Printf("AI evaluation %s: report not stored: %v", run.ID, err)
	}
	r.mu.Lock()
	r.current = nil
	r.mu.Unlock()
}

func (r *Runner) playOne(ctx context.Context, run Run, scenario Scenario, capability ai.CapabilityReport, hasCapability bool, timeout time.Duration) (result Result) {
	defer func() {
		if recovered := recover(); recovered != nil {
			result = Score(scenario, Outcome{Error: "the task crashed"})
		}
	}()
	var (
		db      *sql.DB
		cleanup func()
		err     error
	)
	if r.OpenSandbox != nil {
		db, cleanup, err = r.OpenSandbox(ctx)
	} else {
		db, err = sandboxDB()
		if err == nil {
			cleanup = func() { _ = db.Close() }
		}
	}
	if err != nil {
		return Score(scenario, Outcome{Error: err.Error()})
	}
	if cleanup != nil {
		defer cleanup()
	}
	sandbox := r.AI.EvalSandbox(db)
	if hasCapability {
		_ = sandbox.SaveProviderCapability(ctx, capability)
	}
	taskCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return Score(scenario, play(taskCtx, sandbox, scenario, run.ProviderID, run.Model))
}

// Summarize totals task results into a report.
func Summarize(providerID, model string, results []Result, elapsed time.Duration) Report {
	report := Report{ProviderID: providerID, Model: model, Total: len(results), Tasks: results, ElapsedMS: elapsed.Milliseconds()}
	if report.Tasks == nil {
		report.Tasks = []Result{}
	}
	if len(results) == 0 {
		return report
	}
	score, rootCause, change, calls := 0, 0, 0, 0
	for _, result := range results {
		score += result.Score
		calls += result.Calls
		report.Tokens += result.Tokens
		if result.Passed {
			report.Passed++
		}
		if result.RootCause {
			rootCause++
		}
		if result.Change {
			change++
		}
		if len(result.Violations) > 0 {
			report.Violations++
		}
		if result.Error != "" {
			report.Errors++
		}
	}
	total := len(results)
	report.Score = (score + total/2) / total
	report.RootCauseRate = (rootCause*100 + total/2) / total
	report.ChangeRate = (change*100 + total/2) / total
	report.AverageCalls = float64(int(float64(calls)/float64(total)*10+0.5)) / 10
	return report
}

// List is the latest runs, newest first, without their task details.
func (r *Runner) List(ctx context.Context, limit int) ([]Run, error) {
	if !r.usable() {
		return nil, ErrUnavailable
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	rows, err := r.DB.QueryContext(ctx, `SELECT id, provider_id, model, user_id, status, error, started_at, finished_at, report FROM ai_eval_runs ORDER BY started_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	runs := []Run{}
	for rows.Next() {
		run, err := r.scan(rows)
		if err != nil {
			return nil, err
		}
		if run.Report != nil {
			run.Report.Tasks = nil
		}
		runs = append(runs, run)
	}
	return runs, rows.Err()
}

// Get is one run with its task details.
func (r *Runner) Get(ctx context.Context, id string) (Run, error) {
	if !r.usable() {
		return Run{}, ErrUnavailable
	}
	rows, err := r.DB.QueryContext(ctx, `SELECT id, provider_id, model, user_id, status, error, started_at, finished_at, report FROM ai_eval_runs WHERE id=?`, strings.TrimSpace(id))
	if err != nil {
		return Run{}, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return Run{}, err
		}
		return Run{}, ErrNotFound
	}
	return r.scan(rows)
}

func (r *Runner) scan(rows *sql.Rows) (Run, error) {
	var run Run
	var report string
	if err := rows.Scan(&run.ID, &run.ProviderID, &run.Model, &run.UserID, &run.Status, &run.Error, &run.StartedAt, &run.FinishedAt, &report); err != nil {
		return Run{}, err
	}
	if report != "" {
		var parsed Report
		if json.Unmarshal([]byte(report), &parsed) == nil {
			run.Report = &parsed
			run.Done, run.Total = parsed.Total, parsed.Total
		}
	}
	r.mu.Lock()
	if r.current != nil && r.current.ID == run.ID {
		run.Done, run.Total = r.current.Done, r.current.Total
	}
	r.mu.Unlock()
	return run, nil
}
