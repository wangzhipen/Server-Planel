package blueprint

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"
)

// Run and step states.
const (
	RunRunning   = "running"
	RunSucceeded = "succeeded"
	RunFailed    = "failed"
	RunUndoing   = "undoing"
	RunUndone    = "undone"
	// RunDecide: the panel restarted in the middle of a step that changes the
	// host; it is not retried by itself, a person retries or undoes it.
	RunDecide = "needs_decision"

	StepPending    = "pending"
	StepRunning    = "running"
	StepDone       = "done"
	StepSkipped    = "skipped"
	StepFailed     = "failed"
	StepLater      = "later"
	StepUndone     = "undone"
	StepUndoFailed = "undo_failed"
	StepKept       = "kept"
)

// StepState is one step of a run.
type StepState struct {
	ID         string    `json:"id"`
	Title      Text      `json:"title"`
	Kind       string    `json:"kind"`
	Status     string    `json:"status"`
	Error      string    `json:"error,omitempty"`
	Why        *Text     `json:"why,omitempty"`
	Keep       *Text     `json:"keep,omitempty"`
	Later      bool      `json:"later,omitempty"`
	StartedAt  time.Time `json:"startedAt,omitempty"`
	FinishedAt time.Time `json:"finishedAt,omitempty"`
}

// Run is one execution of a blueprint. It never holds a password: generated
// ones go straight to the credential store and only its id is kept.
type Run struct {
	ID        string            `json:"id"`
	Blueprint string            `json:"blueprint"`
	Version   string            `json:"version"`
	Name      Text              `json:"name"`
	HostID    string            `json:"hostId"`
	UserID    string            `json:"userId"`
	Status    string            `json:"status"`
	Values    Values            `json:"values"`
	Checks    []Check           `json:"checks"`
	Steps     []StepState       `json:"steps"`
	Out       map[string]string `json:"out"`
	Sheet     []SheetLine       `json:"sheet,omitempty"`
	Error     string            `json:"error,omitempty"`
	CreatedAt time.Time         `json:"createdAt"`
	UpdatedAt time.Time         `json:"updatedAt"`
}

// Active: the run is doing something now.
func (r Run) Active() bool { return r.Status == RunRunning || r.Status == RunUndoing }

// Pending is how many steps wait for later (a certificate).
func (r Run) Pending() int {
	count := 0
	for _, step := range r.Steps {
		if step.Status == StepLater {
			count++
		}
	}
	return count
}

// Progress in percent.
func (r Run) Progress() int {
	if len(r.Steps) == 0 {
		return 0
	}
	finished := 0
	for _, step := range r.Steps {
		switch step.Status {
		case StepDone, StepSkipped, StepLater, StepUndone, StepKept:
			finished++
		}
	}
	return finished * 100 / len(r.Steps)
}

// BlockedError: a check blocks the run; the plan says which.
type BlockedError struct{ Plan Plan }

func (e BlockedError) Error() string {
	for _, check := range e.Plan.Checks {
		if check.Level == Block {
			return check.Message.Zh
		}
	}
	return "预检没有通过"
}

var (
	ErrRunNotFound = errors.New("blueprint run not found")
	ErrRunBusy     = errors.New("这次运行正在进行，等它结束")
	ErrRunState    = errors.New("这次运行现在不能这样操作")
	ErrForbidden   = errors.New("只有发起人或管理员能操作这次运行")
	ErrConflict    = errors.New("这台主机上有一次运行正在创建同名的站点或数据库")
)

// Actor is the person asking.
type Actor struct {
	ID    string
	Admin bool
}

// Runner executes runs and keeps them in the store.
type Runner struct {
	Catalog *Catalog
	Store   Store
	// Facts reads the host as this person sees it.
	Facts func(ctx context.Context, userID, hostID string, values Values) (Facts, error)
	// Caller calls the panel API as this person for this run.
	Caller func(userID, runID string) Caller
	// Changed is told about every saved state (task center, duty feed).
	Changed func(Run)
	// Wait between polls of a task; tests make it short.
	Wait time.Duration
	Now  func() time.Time

	mu     sync.Mutex
	active map[string]bool
	wg     sync.WaitGroup
}

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now().UTC()
}

func newRunID() string {
	buffer := make([]byte, 8)
	_, _ = rand.Read(buffer)
	return "bp_" + hex.EncodeToString(buffer)
}

// Plan resolves the parameters, reads the host and runs the checks. It
// changes nothing.
func (r *Runner) Plan(ctx context.Context, actor Actor, id, hostID string, input Values) (Plan, error) {
	blueprint, err := r.Catalog.Get(id)
	if err != nil {
		return Plan{}, err
	}
	values, err := blueprint.Resolve(input)
	if err != nil {
		return Plan{}, err
	}
	facts, err := r.Facts(ctx, actor.ID, hostID, values)
	if err != nil {
		return Plan{}, err
	}
	return blueprint.MakePlan(hostID, values, facts), nil
}

func (r *Runner) save(ctx context.Context, run *Run) error {
	run.UpdatedAt = r.now()
	if err := r.Store.Save(ctx, *run); err != nil {
		return err
	}
	if r.Changed != nil {
		r.Changed(*run)
	}
	return nil
}

func (r *Runner) claim(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active == nil {
		r.active = map[string]bool{}
	}
	if r.active[id] {
		return false
	}
	r.active[id] = true
	return true
}

func (r *Runner) release(id string) {
	r.mu.Lock()
	delete(r.active, id)
	r.mu.Unlock()
}

// Drain waits for the runs started in this process (tests, shutdown).
func (r *Runner) Drain() { r.wg.Wait() }

// Start plans, refuses on a blocking check, saves the run and executes it in
// the background.
func (r *Runner) Start(ctx context.Context, actor Actor, id, hostID string, input Values) (Run, error) {
	plan, err := r.Plan(ctx, actor, id, hostID, input)
	if err != nil {
		return Run{}, err
	}
	if plan.Blocked {
		return Run{}, BlockedError{Plan: plan}
	}
	if err := r.conflict(ctx, hostID, plan.Values); err != nil {
		return Run{}, err
	}
	blueprint, _ := r.Catalog.Get(id)
	now := r.now()
	run := Run{ID: newRunID(), Blueprint: blueprint.ID, Version: blueprint.Version, Name: blueprint.Name, HostID: hostID, UserID: actor.ID, Status: RunRunning, Values: plan.Values, Checks: plan.Checks, Out: map[string]string{}, CreatedAt: now}
	for _, step := range plan.Steps {
		state := StepState{ID: step.ID, Title: step.Title, Kind: step.Kind, Status: StepPending, Why: step.Why, Keep: step.Keep, Later: step.Later}
		if step.Skipped {
			state.Status = StepSkipped
			run.Out[step.ID+".skipped"] = "1"
		}
		run.Steps = append(run.Steps, state)
	}
	if err := r.save(ctx, &run); err != nil {
		return Run{}, err
	}
	r.launch(run, actor.ID, r.execute)
	return run, nil
}

// conflict: another active run on the host creates the same site or database.
func (r *Runner) conflict(ctx context.Context, hostID string, values Values) error {
	runs, err := r.Store.List(ctx, Filter{HostID: hostID, Active: true})
	if err != nil {
		return err
	}
	for _, other := range runs {
		for _, key := range []string{"domain", "database", "dbuser"} {
			if values[key] != "" && other.Values[key] == values[key] {
				return ErrConflict
			}
		}
	}
	return nil
}

func (r *Runner) launch(run Run, userID string, work func(context.Context, *Run, string)) {
	if !r.claim(run.ID) {
		return
	}
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		defer r.release(run.ID)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Hour)
		defer cancel()
		work(ctx, &run, userID)
	}()
}

func (r *Runner) exec(ctx context.Context, run *Run, userID string) (*Exec, Blueprint, error) {
	blueprint, err := r.Catalog.Get(run.Blueprint)
	if err != nil {
		return nil, blueprint, err
	}
	facts, err := r.Facts(ctx, userID, run.HostID, run.Values)
	if err != nil {
		return nil, blueprint, err
	}
	if run.Out == nil {
		run.Out = map[string]string{}
	}
	return &Exec{HostID: run.HostID, Values: run.Values, Facts: facts, Out: run.Out, Call: r.Caller(userID, run.ID), Wait: r.Wait}, blueprint, nil
}

func stepByID(blueprint Blueprint, id string) (Step, bool) {
	for _, step := range blueprint.Steps {
		if step.ID == id {
			return step, true
		}
	}
	return Step{}, false
}

func clip(message string) string {
	message = strings.TrimSpace(message)
	if len(message) > 600 {
		message = message[:600]
	}
	return message
}

// execute runs the pending steps in order and stops at the first failure.
func (r *Runner) execute(ctx context.Context, run *Run, userID string) {
	x, blueprint, err := r.exec(ctx, run, userID)
	if err != nil {
		run.Status, run.Error = RunFailed, clip(err.Error())
		_ = r.save(context.Background(), run)
		return
	}
	for index := range run.Steps {
		state := &run.Steps[index]
		if state.Status != StepPending {
			continue
		}
		step, ok := stepByID(blueprint, state.ID)
		if !ok {
			state.Status, state.Error = StepFailed, "this step is no longer in the blueprint"
			run.Status, run.Error = RunFailed, state.Error
			_ = r.save(context.Background(), run)
			return
		}
		state.Status, state.StartedAt, state.Error = StepRunning, r.now(), ""
		_ = r.save(context.Background(), run)
		err := step.Run(ctx, x)
		state.FinishedAt = r.now()
		if err != nil {
			if step.Later {
				state.Status, state.Error = StepLater, clip(err.Error())
				_ = r.save(context.Background(), run)
				continue
			}
			state.Status, state.Error = StepFailed, clip(err.Error())
			run.Status, run.Error = RunFailed, state.Title.Zh+"："+state.Error
			_ = r.save(context.Background(), run)
			return
		}
		state.Status = StepDone
		_ = r.save(context.Background(), run)
	}
	run.Status, run.Error = RunSucceeded, ""
	run.Sheet = blueprint.Sheet(run.Values, run.Out)
	_ = r.save(context.Background(), run)
}

// Get returns a run to its starter or an administrator.
func (r *Runner) Get(ctx context.Context, actor Actor, id string) (Run, error) {
	run, err := r.Store.Get(ctx, id)
	if err != nil {
		return Run{}, err
	}
	if !actor.Admin && run.UserID != actor.ID {
		return Run{}, ErrRunNotFound
	}
	return run, nil
}

// List: a person sees their own runs, an administrator all.
func (r *Runner) List(ctx context.Context, actor Actor, filter Filter) ([]Run, error) {
	if !actor.Admin {
		filter.UserID = actor.ID
	}
	return r.Store.List(ctx, filter)
}

func (r *Runner) mutable(ctx context.Context, actor Actor, id string) (Run, error) {
	run, err := r.Get(ctx, actor, id)
	if err != nil {
		return Run{}, err
	}
	r.mu.Lock()
	busy := r.active[id]
	r.mu.Unlock()
	if busy || run.Active() && run.Status != RunDecide {
		return Run{}, ErrRunBusy
	}
	return run, nil
}

// Retry continues a failed or interrupted run from the step it stopped at.
func (r *Runner) Retry(ctx context.Context, actor Actor, id string) (Run, error) {
	run, err := r.mutable(ctx, actor, id)
	if err != nil {
		return Run{}, err
	}
	if run.Status != RunFailed && run.Status != RunDecide {
		return Run{}, ErrRunState
	}
	for index := range run.Steps {
		if run.Steps[index].Status == StepFailed || run.Steps[index].Status == StepRunning {
			run.Steps[index].Status, run.Steps[index].Error = StepPending, ""
		}
	}
	run.Status, run.Error = RunRunning, ""
	if err := r.save(ctx, &run); err != nil {
		return Run{}, err
	}
	r.launch(run, actor.ID, r.execute)
	return run, nil
}

// Undo removes, newest first, only what this run created. Software stays.
func (r *Runner) Undo(ctx context.Context, actor Actor, id string) (Run, error) {
	run, err := r.mutable(ctx, actor, id)
	if err != nil {
		return Run{}, err
	}
	if run.Status == RunUndone {
		return Run{}, ErrRunState
	}
	run.Status, run.Error = RunUndoing, ""
	if err := r.save(ctx, &run); err != nil {
		return Run{}, err
	}
	r.launch(run, actor.ID, r.undo)
	return run, nil
}

func (r *Runner) undo(ctx context.Context, run *Run, userID string) {
	x, blueprint, err := r.exec(ctx, run, userID)
	if err != nil {
		run.Status, run.Error = RunFailed, clip(err.Error())
		_ = r.save(context.Background(), run)
		return
	}
	failures := []string{}
	for index := len(run.Steps) - 1; index >= 0; index-- {
		state := &run.Steps[index]
		// A failed or interrupted step may have created part of its
		// object: its undo removes what is there.
		if state.Status != StepDone && state.Status != StepFailed && state.Status != StepRunning && state.Status != StepUndoFailed {
			if state.Status == StepPending || state.Status == StepLater {
				state.Status = StepUndone
			}
			continue
		}
		step, ok := stepByID(blueprint, state.ID)
		if !ok || step.Undo == nil {
			state.Status = StepKept
			continue
		}
		if err := step.Undo(ctx, x); err != nil {
			if state.Status != StepDone && notFound(err) {
				state.Status, state.Error = StepUndone, ""
				continue
			}
			state.Status, state.Error = StepUndoFailed, clip(err.Error())
			failures = append(failures, state.Title.Zh+"："+state.Error)
			continue
		}
		state.Status, state.Error = StepUndone, ""
	}
	run.Sheet = nil
	if len(failures) > 0 {
		run.Status, run.Error = RunFailed, "撤销没有全部完成："+strings.Join(failures, "；")
	} else {
		run.Status = RunUndone
	}
	_ = r.save(context.Background(), run)
}

func notFound(err error) bool {
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "not found") || strings.Contains(message, "不存在") || strings.Contains(message, "404")
}

// Recover runs once at start: a run stopped between steps continues; one
// stopped inside a step waits for a person (the step may have half-changed
// the host).
func (r *Runner) Recover(ctx context.Context) error {
	runs, err := r.Store.List(ctx, Filter{Active: true})
	if err != nil {
		return err
	}
	for _, run := range runs {
		inside := false
		for index := range run.Steps {
			if run.Steps[index].Status == StepRunning {
				inside = true
				run.Steps[index].Error = "面板重启时这一步还没完成"
			}
		}
		if run.Status == RunUndoing {
			inside = true
		}
		if inside {
			run.Status, run.Error = RunDecide, "面板重启打断了这次运行：确认主机状态后重试或撤销"
			_ = r.save(ctx, &run)
			continue
		}
		r.launch(run, run.UserID, r.execute)
	}
	return nil
}

// Later tries the steps that wait (certificates) again; the panel calls it
// every hour.
func (r *Runner) Later(ctx context.Context) {
	runs, err := r.Store.List(ctx, Filter{Status: RunSucceeded, Later: true})
	if err != nil {
		return
	}
	for _, run := range runs {
		if run.Pending() == 0 || !r.claim(run.ID) {
			continue
		}
		func() {
			defer r.release(run.ID)
			x, blueprint, err := r.exec(ctx, &run, run.UserID)
			if err != nil {
				return
			}
			changed := false
			for index := range run.Steps {
				state := &run.Steps[index]
				step, ok := stepByID(blueprint, state.ID)
				if state.Status != StepLater || !ok {
					continue
				}
				if err := step.Run(ctx, x); err != nil {
					if clip(err.Error()) != state.Error {
						state.Error, changed = clip(err.Error()), true
					}
					continue
				}
				state.Status, state.Error, state.FinishedAt, changed = StepDone, "", r.now(), true
				run.Out[state.ID+".lateAt"] = state.FinishedAt.Format(time.RFC3339)
			}
			if changed {
				run.Sheet = blueprint.Sheet(run.Values, run.Out)
				_ = r.save(ctx, &run)
			}
		}()
	}
}
