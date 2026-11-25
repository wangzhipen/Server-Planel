package taskcenter

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/google/uuid"
)

var (
	ErrNotFound          = errors.New("task does not exist")
	ErrDenied            = errors.New("task access denied")
	ErrInvalidTransition = errors.New("task state does not allow this operation")
	ErrInvalidTask       = errors.New("task is invalid")
	ErrNotCancellable    = errors.New("task cannot be cancelled while its source operation is running")
	ErrAlreadyRunning    = errors.New("task is already running")
	ErrUnavailable       = errors.New("task cancellation persistence is unavailable")
	ErrInvalidRetention  = errors.New("task retention policy is invalid")
)

type Store interface {
	Create(context.Context, Task) (Task, error)
	Get(context.Context, string) (Task, error)
	List(context.Context, Filter) ([]Task, int, error)
	Transition(context.Context, string, Status, string, time.Time) (Task, error)
	AddLog(context.Context, string, string, string, time.Time) error
	Logs(context.Context, string, int, int) ([]Log, error)
}
type stageStore interface {
	SetStage(context.Context, Stage) (Stage, error)
	Stages(context.Context, string) ([]Stage, error)
}
type fieldUpdater interface {
	UpdateFields(context.Context, string, Status, int, string, string, time.Time) (Task, error)
}
type retryUpdater interface {
	UpdateRetry(context.Context, string, string, int) (Task, error)
}
type retryMetadataUpdater interface {
	UpdateRetryMetadata(context.Context, string, string, string, string) (Task, error)
}

type retryLookup interface {
	FindRetry(context.Context, string, string) (Task, error)
}

// retryCreator performs the parent lookup and child insert under one durable
// write lock. It protects retry idempotency across multiple panel processes,
// including databases that predate the unique retry index.
type retryCreator interface {
	CreateRetry(context.Context, Task) (Task, error)
}
type cancelRequester interface {
	RequestCancel(context.Context, string, time.Time) (Task, error)
}

type retentionStore interface {
	Prune(context.Context, time.Time, int, bool) (RetentionReport, error)
}
type deleteStore interface {
	Delete(context.Context, string) error
}
type summaryStore interface {
	Summary(context.Context, Filter, time.Time) (Summary, error)
}

// PausableSourceAdapter is an optional extension for source adapters that
// support pausing and resuming an active operation.
type PausableSourceAdapter interface {
	Pause(context.Context, Task) (Task, error)
	Resume(context.Context, Task) (Task, error)
}

const maxRetryCacheEntries = 2000

// ClaimNext delegates durable worker ownership to the PostgreSQL lease store.
// It is intentionally unavailable for fixture stores so tests cannot silently
// exercise a weaker claim protocol.
func (s *Service) ClaimNext(ctx context.Context, worker string, ttl time.Duration) (Task, error) {
	if s == nil || s.Store == nil {
		return Task{}, ErrUnavailable
	}
	store, ok := s.Store.(LeaseStore)
	if !ok {
		return Task{}, ErrUnavailable
	}
	return store.ClaimNext(ctx, worker, ttl)
}

func (s *Service) HeartbeatLease(ctx context.Context, taskID, worker string, ttl time.Duration) error {
	if s == nil || s.Store == nil {
		return ErrUnavailable
	}
	store, ok := s.Store.(LeaseStore)
	if !ok {
		return ErrUnavailable
	}
	return store.HeartbeatLease(ctx, taskID, worker, ttl)
}

func (s *Service) ReleaseLease(ctx context.Context, taskID, worker string) error {
	if s == nil || s.Store == nil {
		return ErrUnavailable
	}
	store, ok := s.Store.(LeaseStore)
	if !ok {
		return ErrUnavailable
	}
	return store.ReleaseLease(ctx, taskID, worker)
}

func (s *Service) RecoverExpiredLeases(ctx context.Context, now time.Time) (int64, error) {
	if s == nil || s.Store == nil {
		return 0, ErrUnavailable
	}
	store, ok := s.Store.(LeaseStore)
	if !ok {
		return 0, ErrUnavailable
	}
	return store.RecoverExpiredLeases(ctx, now)
}

// SourceAdapter is the single extension seam used by source-specific long
// operations. Task Center still owns persistence, cancellation contexts and
// recovery scanning; adapters only decide how a source reaches a safe state.
type SourceAdapter interface {
	Cancel(context.Context, Task) (Task, error)
	Retry(context.Context, hosts.User, Task, Task) (Task, error)
	RecoverInterrupted(context.Context, hosts.User, Task) (Task, error)
}

type Service struct {
	Store Store
	Now   func() time.Time
	// OnEvent is invoked after a durable lifecycle write. It must be
	// non-blocking; the web server uses it to publish one authenticated SSE
	// event for all pages instead of each page polling the same task.
	OnEvent           func(context.Context, LifecycleEvent)
	AccessibleHostIDs func(context.Context, string, string) ([]string, error)
	// lifecycle is owned by the process/server, while request contexts only
	// govern admission. Durable workers must survive a disconnected HTTP
	// request but stop when the owning process is shutting down.
	lifecycle       context.Context
	lifecycleCancel context.CancelFunc
	// Source adapters let the shared lifecycle delegate cancel/retry to the
	// underlying executor without importing source packages. Retry receives a
	// durable reservation created by Task Center before any source side effect.
	CancelSource func(context.Context, Task) (Task, error)
	RetrySource  func(context.Context, Task, Task) (Task, error)
	// SourceActive reports a task its source has taken over again after a
	// restart; recovery leaves such a task as it is.
	SourceActive func(Task) bool
	mu           sync.Mutex
	adapters     map[Source]SourceAdapter
	running      map[string]context.CancelFunc
	sched        *taskScheduler
	retryMu      sync.Mutex
	retryCache   map[string]Task
}

func NewService(store Store) *Service {
	lifecycle, cancel := context.WithCancel(context.Background())
	return &Service{Store: store, Now: time.Now, lifecycle: lifecycle, lifecycleCancel: cancel, adapters: map[Source]SourceAdapter{}, running: map[string]context.CancelFunc{}, sched: newTaskScheduler(), retryCache: map[string]Task{}}
}

// SetLifecycleContext binds worker lifetime to the embedding server. It is
// intentionally separate from Run's request context so accepted durable work
// is not cancelled merely because an HTTP client disconnected.
func (s *Service) SetLifecycleContext(ctx context.Context) {
	if s == nil || ctx == nil {
		return
	}
	s.mu.Lock()
	if s.lifecycleCancel != nil {
		s.lifecycleCancel()
	}
	s.lifecycle, s.lifecycleCancel = context.WithCancel(ctx)
	s.mu.Unlock()
}

// Shutdown stops all durable workers owned by this service. Persisted task
// state remains available for the normal interrupted-task recovery pass.
func (s *Service) Shutdown() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.lifecycleCancel != nil {
		s.lifecycleCancel()
	}
	s.mu.Unlock()
}

func (s *Service) workerLifecycle() context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lifecycle == nil {
		s.lifecycle, s.lifecycleCancel = context.WithCancel(context.Background())
	}
	return s.lifecycle
}

func (s *Service) RegisterSourceAdapter(source Source, adapter SourceAdapter) {
	if s == nil || source == "" || adapter == nil {
		return
	}
	s.mu.Lock()
	if s.adapters == nil {
		s.adapters = map[Source]SourceAdapter{}
	}
	s.adapters[source] = adapter
	s.mu.Unlock()
}

func (s *Service) now() time.Time {
	if s != nil && s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) Create(ctx context.Context, task Task) (Task, error) {
	if s == nil || s.Store == nil {
		return Task{}, errors.New("task center is unavailable")
	}
	var err error
	if task, err = s.prepareCreate(task); err != nil {
		return Task{}, err
	}
	created, err := s.Store.Create(ctx, task)
	if err != nil && task.ID != "" {
		// Source services mirror their durable task through OnCreate. A retry
		// reservation already owns this ID, so the mirror write is an
		// idempotent read when it carries the same owner/source identity.
		if existing, getErr := s.Store.Get(ctx, task.ID); getErr == nil && existing.UserID == task.UserID && existing.Source == task.Source {
			return existing, nil
		}
	}
	if err == nil {
		s.emit(ctx, LifecycleEvent{UserID: created.UserID, TaskID: created.ID, HostID: created.HostID, Source: created.Source, Status: created.Status, Progress: created.Progress, Created: true})
	}
	return created, err
}

// SetStage persists one bounded stage transition for a durable task. Sources
// may emit stages opportunistically; Task Center remains the authorization and
// persistence boundary and never reports a stage for another user's task.
func (s *Service) SetStage(ctx context.Context, userID, role string, stage Stage) (Stage, error) {
	if s == nil || s.Store == nil {
		return Stage{}, ErrUnavailable
	}
	stage.TaskID = strings.TrimSpace(stage.TaskID)
	stage.Name = strings.TrimSpace(stage.Name)
	stage.Message = strings.TrimSpace(stage.Message)
	if stage.Sequence < 0 || stage.Sequence > 1000 || len(stage.Name) > 128 || len(stage.Message) > 2048 || stage.TaskID == "" || stage.Name == "" || stage.Progress < 0 || stage.Progress > 100 || !validStageStatus(stage.Status) {
		return Stage{}, ErrInvalidTask
	}
	if _, err := s.Get(ctx, userID, role, stage.TaskID); err != nil {
		return Stage{}, err
	}
	store, ok := s.Store.(stageStore)
	if !ok {
		return Stage{}, ErrUnavailable
	}
	return store.SetStage(ctx, stage)
}

func validStageStatus(status string) bool {
	switch status {
	case "", "queued", "running", "success", "failed", "cancelled", "skipped":
		return true
	default:
		return false
	}
}

func (s *Service) Stages(ctx context.Context, userID, role, taskID string) ([]Stage, error) {
	if s == nil || s.Store == nil {
		return nil, ErrUnavailable
	}
	if _, err := s.Get(ctx, userID, role, taskID); err != nil {
		return nil, err
	}
	store, ok := s.Store.(stageStore)
	if !ok {
		return nil, ErrUnavailable
	}
	return store.Stages(ctx, taskID)
}

// SyncMirror keeps a source-specific task projection aligned with the shared
// lifecycle. It is intentionally best-effort at the call site, but applies
// the same transition guard and durable store semantics as normal updates.
// A terminal mirror is never regressed by a late source callback.
func (s *Service) SyncMirror(ctx context.Context, item Task) (Task, error) {
	if s == nil || s.Store == nil || item.ID == "" {
		return Task{}, ErrInvalidTask
	}
	existing, err := s.Store.Get(ctx, item.ID)
	if errors.Is(err, ErrNotFound) {
		seed := item
		if seed.Status != Queued {
			seed.Status = Queued
			seed.Progress = 0
		}
		created, createErr := s.Create(ctx, seed)
		if createErr != nil || item.Status == Queued {
			return created, createErr
		}
		return s.SyncMirror(ctx, item)
	}
	if err != nil {
		return Task{}, err
	}
	if existing.UserID != item.UserID || existing.Source != item.Source {
		return Task{}, ErrDenied
	}
	if existing.Terminal() && existing.Status != item.Status {
		return existing, nil
	}
	// Nothing new about a finished task: leave it alone, so a restart does
	// not make old tasks look just finished or keep them from being pruned.
	if existing.Terminal() && redact(item.Message) == existing.Message && redact(item.ErrorMessage) == existing.ErrorMessage && (item.Progress < 0 || item.Progress == existing.Progress) {
		return existing, nil
	}
	if existing.Status == Queued && item.Status == Success {
		// A source may have completed while the panel was down. Preserve the
		// lifecycle invariant by recording the implicit running phase before
		// projecting the terminal success state.
		updated, transitionErr := s.Transition(ctx, existing.UserID, "admin", existing.ID, Running, "source completed while panel was offline")
		if transitionErr != nil {
			return Task{}, transitionErr
		}
		existing = updated
	}
	if existing.Status != item.Status {
		if !validTransition(existing.Status, item.Status) {
			return existing, nil
		}
		updated, transitionErr := s.Transition(ctx, existing.UserID, "admin", existing.ID, item.Status, item.Message)
		if transitionErr != nil {
			return Task{}, transitionErr
		}
		existing = updated
	}
	if updater, ok := s.Store.(fieldUpdater); ok {
		progress := item.Progress
		if progress < 0 {
			progress = existing.Progress
		}
		updated, updateErr := updater.UpdateFields(ctx, existing.ID, existing.Status, progress, redact(item.Message), redact(item.ErrorMessage), s.now())
		if updateErr != nil {
			return Task{}, updateErr
		}
		if updated.Progress != existing.Progress || updated.Message != existing.Message || updated.ErrorMessage != existing.ErrorMessage || updated.Status != existing.Status {
			s.emit(ctx, LifecycleEvent{UserID: updated.UserID, TaskID: updated.ID, HostID: updated.HostID, Source: updated.Source, Status: updated.Status, Progress: updated.Progress})
		}
		return updated, nil
	}
	return existing, nil
}

func (s *Service) prepareCreate(task Task) (Task, error) {
	if task.UserID == "" || task.Source == "" || task.Name == "" {
		return Task{}, ErrInvalidTask
	}
	if !validSource(task.Source) {
		return Task{}, ErrInvalidTask
	}
	if task.ID == "" {
		task.ID = uuid.NewString()
	}
	if task.Status == "" {
		task.Status = Queued
	}
	if task.Status != Queued {
		return Task{}, ErrInvalidTask
	}
	task.Message = redact(task.Message)
	task.ErrorMessage = redact(task.ErrorMessage)
	task.CreatedAt, task.UpdatedAt = s.now(), s.now()
	if task.Attempt < 1 {
		task.Attempt = 1
	}
	return task, nil
}

func validSource(source Source) bool {
	return source == SourceTransfer || source == SourceSoftware || source == SourceOperations || source == SourceDocker || source == SourceBatch || source == SourceDatabase || source == SourceBackup || source == SourceDeployment || source == SourceVMLab || source == SourceSecurity || source == SourceK8s || source == SourceRunbook || source == SourceFiles || source == SourceBlueprint || source == SourceDrill
}

func (s *Service) Get(ctx context.Context, userID, role, id string) (Task, error) {
	task, err := s.Store.Get(ctx, id)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return Task{}, ErrNotFound
		}
		return Task{}, err
	}
	if role != "admin" && task.UserID != userID {
		return Task{}, ErrDenied
	}
	return task, nil
}

func (s *Service) List(ctx context.Context, userID, role string, filter Filter) ([]Task, int, error) {
	if role != "admin" {
		filter.UserID = userID
		if filter.HostID == "" && s.AccessibleHostIDs != nil {
			hostIDs, err := s.AccessibleHostIDs(ctx, userID, role)
			if err != nil {
				return nil, 0, err
			}
			filter.HostIDs = hostIDs
		}
	}
	return s.Store.List(ctx, filter)
}

func (s *Service) Transition(ctx context.Context, userID, role, id string, status Status, message string) (Task, error) {
	task, err := s.Get(ctx, userID, role, id)
	if err != nil {
		return Task{}, err
	}
	if !validStatus(status) || !validTransition(task.Status, status) {
		return Task{}, ErrInvalidTransition
	}
	now := s.now()
	updated, err := s.Store.Transition(ctx, id, status, redact(message), now)
	if err != nil {
		return Task{}, err
	}
	// Preserve timestamps for minimal in-memory test stores that do not set
	// StartedAt/FinishedAt internally; durable stores already return the
	// authoritative persisted values and must not be overwritten.
	if status == Running && updated.StartedAt.IsZero() {
		if !task.StartedAt.IsZero() {
			updated.StartedAt = task.StartedAt
		} else {
			updated.StartedAt = now
		}
	}
	if (status == Success || status == Failed || status == Cancelled || status == Interrupted) && updated.FinishedAt.IsZero() {
		if !task.FinishedAt.IsZero() {
			updated.FinishedAt = task.FinishedAt
		} else {
			updated.FinishedAt = now
		}
	}
	s.emit(ctx, LifecycleEvent{UserID: updated.UserID, TaskID: updated.ID, HostID: updated.HostID, Source: updated.Source, Status: updated.Status, Progress: updated.Progress})
	return updated, nil
}

// RequestCancel records intent without prematurely claiming that the source
// operation has stopped. The source adapter is responsible for acknowledging
// the request with a terminal Cancelled state after its safe boundary.
func (s *Service) RequestCancel(ctx context.Context, userID, role, id string) (Task, error) {
	task, err := s.Get(ctx, userID, role, id)
	if err != nil {
		return Task{}, err
	}
	if task.Terminal() || task.Status == Success || task.Status == Failed || task.Status == Cancelled {
		return Task{}, ErrInvalidTransition
	}
	if updater, ok := s.Store.(cancelRequester); ok {
		return updater.RequestCancel(ctx, id, s.now())
	}
	// Returning an in-memory flag here used to report success while losing the
	// cancellation intent on process restart. Every durable store must expose
	// RequestCancel so workers and recovery see the same state.
	return Task{}, ErrUnavailable
}

// Run executes a source operation under the shared Task Center cancellation
// context. The callback must persist source-specific state; this method only
// supplies lifecycle fallback when the callback exits unexpectedly.
func (s *Service) Run(ctx context.Context, task Task, execute func(context.Context) error) error {
	if s == nil || s.Store == nil || task.ID == "" || execute == nil {
		return ErrInvalidTask
	}
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	lifecycle := s.workerLifecycle()
	s.mu.Lock()
	if _, exists := s.running[task.ID]; exists {
		s.mu.Unlock()
		return ErrAlreadyRunning
	}
	workerCtx, cancel := context.WithCancel(lifecycle)
	s.running[task.ID] = cancel
	s.mu.Unlock()
	go func() {
		defer func() {
			if r := recover(); r != nil {
				s.recordWorkerFailure(task, fmt.Errorf("worker panic: %v", r))
			}
			s.mu.Lock()
			delete(s.running, task.ID)
			s.mu.Unlock()
		}()
		current, getErr := s.Store.Get(context.Background(), task.ID)
		if getErr != nil {
			s.recordWorkerFailure(task, getErr)
			return
		}
		if current.Terminal() {
			return
		}
		// A durable worker must claim a queued task through the store's
		// compare-and-set transition before it can execute. A second process
		// observing the task after that transition has no claim and must leave
		// the owner's running task untouched; recording a failure here would
		// corrupt an otherwise healthy operation.
		if current.Status != Queued {
			return
		}
		if current.CancelRequested {
			_, _ = s.Transition(context.Background(), current.UserID, "admin", task.ID, Cancelled, "任务已取消")
			return
		}
		// Wait for delayed RunAfter and DependsOn prerequisite tasks before
		// acquiring a concurrency slot.
		if !current.RunAfter.IsZero() || current.DependsOn != "" {
			ready, waitErr := s.waitForSchedule(workerCtx, current)
			if waitErr != nil {
				if errors.Is(waitErr, context.Canceled) {
					_, _ = s.Transition(context.Background(), current.UserID, "admin", task.ID, Cancelled, "任务已取消")
				}
				return
			}
			current = ready
			if current.Status != Queued || current.Terminal() {
				return
			}
		}
		// Enforce global / per-host / per-source concurrency limits with priority ordering.
		sched := s.scheduler()
		if slotErr := sched.acquire(workerCtx, current); slotErr != nil {
			if errors.Is(slotErr, context.Canceled) {
				_, _ = s.Transition(context.Background(), current.UserID, "admin", task.ID, Cancelled, "任务已取消")
			}
			return
		}
		defer sched.release(current)

		started, transitionErr := s.Transition(context.Background(), current.UserID, "admin", task.ID, Running, "任务执行中")
		if transitionErr != nil {
			latest, latestErr := s.Store.Get(context.Background(), task.ID)
			if latestErr == nil && latest.Status != Queued {
				return
			}
			s.recordWorkerFailure(current, transitionErr)
			return
		}
		current = started
		if current.Terminal() {
			return
		}
		if current.CancelRequested {
			cancel()
		}
		execCtx := workerCtx
		var timeoutCancel context.CancelFunc
		if current.TimeoutSeconds > 0 {
			execCtx, timeoutCancel = context.WithTimeout(workerCtx, time.Duration(current.TimeoutSeconds)*time.Second)
			defer timeoutCancel()
		}
		err := execute(execCtx)
		if err == nil && execCtx.Err() != nil {
			err = execCtx.Err()
		}
		current, getErr = s.Store.Get(context.Background(), task.ID)
		if getErr != nil {
			s.recordWorkerFailure(task, getErr)
			return
		}
		if current.Terminal() || current.Status == Success || current.Status == Failed || current.Status == Cancelled {
			return
		}
		status := Failed
		message := "任务执行失败"
		if errors.Is(err, context.Canceled) {
			if current.Status == Running {
				if cancelling, transitionErr := s.Transition(context.Background(), current.UserID, "admin", task.ID, Cancelling, "任务正在取消"); transitionErr == nil {
					current = cancelling
				}
			}
			status = Cancelled
			message = "任务已取消"
		} else if err != nil {
			message += ": " + redact(err.Error())
		} else {
			status = Success
			message = "任务完成"
		}
		if _, transitionErr := s.Transition(context.Background(), current.UserID, "admin", task.ID, status, message); transitionErr != nil {
			s.recordWorkerFailure(current, transitionErr)
		}
	}()
	return nil
}

// recordWorkerFailure keeps an asynchronous worker failure visible when a
// source callback cannot complete its normal terminal transition. It is
// deliberately best-effort: if the store itself is unavailable there is no
// durable state in which to record the failure.
func (s *Service) recordWorkerFailure(task Task, cause error) {
	if s == nil || s.Store == nil || task.ID == "" {
		return
	}
	current, err := s.Store.Get(context.Background(), task.ID)
	if err != nil || current.Terminal() {
		return
	}
	message := "任务生命周期同步失败"
	if cause != nil {
		message += ": " + redact(cause.Error())
	}
	if _, err = s.Store.Transition(context.Background(), task.ID, Failed, message, s.now()); err != nil {
		_ = s.Store.AddLog(context.Background(), task.ID, "error", message, s.now())
	}
}

// CancelExecution is used by a source adapter after it has passed its own
// phase safety check. It only cancels the context; terminal state is recorded
// by the operation callback after cleanup.
func (s *Service) CancelExecution(id string) bool {
	s.mu.Lock()
	cancel, ok := s.running[id]
	s.mu.Unlock()
	if ok {
		cancel()
	}
	return ok
}

// UpdateFields mirrors source-specific progress and failure details while
// retaining the same permission and transition checks as Transition.
func (s *Service) UpdateFields(ctx context.Context, userID, role, id string, status Status, progress int, message, errorMessage string) (Task, error) {
	task, err := s.Get(ctx, userID, role, id)
	if err != nil {
		return Task{}, err
	}
	if !validStatus(status) || !validTransition(task.Status, status) {
		return Task{}, ErrInvalidTransition
	}
	if updater, ok := s.Store.(fieldUpdater); ok {
		if progress < 0 {
			progress = task.Progress
		}
		updated, updateErr := updater.UpdateFields(ctx, id, status, progress, redact(message), redact(errorMessage), s.now())
		if updateErr == nil {
			s.emit(ctx, LifecycleEvent{UserID: updated.UserID, TaskID: updated.ID, HostID: updated.HostID, Source: updated.Source, Status: updated.Status, Progress: updated.Progress})
		}
		return updated, updateErr
	}
	return s.Transition(ctx, userID, role, id, status, message)
}

func (s *Service) emit(ctx context.Context, event LifecycleEvent) {
	if s == nil || s.OnEvent == nil || event.TaskID == "" {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.OnEvent(ctx, event)
}

func (s *Service) Cancel(ctx context.Context, userID, role, id string) (Task, error) {
	current, err := s.Get(ctx, userID, role, id)
	if err != nil {
		return Task{}, err
	}
	s.mu.Lock()
	adapter := s.adapters[current.Source]
	_, running := s.running[current.ID]
	s.mu.Unlock()
	if adapter != nil {
		updated, cancelErr := adapter.Cancel(ctx, current)
		if cancelErr != nil {
			return Task{}, cancelErr
		}
		if updated.ID == "" {
			return Task{}, ErrNotCancellable
		}
		return updated, nil
	}
	if s != nil && s.CancelSource != nil {
		if updated, err := s.CancelSource(ctx, current); err != nil {
			return Task{}, err
		} else if updated.ID != "" {
			return updated, nil
		} else if running {
			// A source that cannot acknowledge cancellation must not be marked
			// terminal while its callback is still executing.
			return Task{}, ErrNotCancellable
		}
	}
	if current.Status == Running || current.Status == Cancelling {
		// Without a source adapter there is no executor acknowledgement. Keep
		// the durable task non-terminal instead of claiming cancellation while
		// the remote operation may still be mutating resources.
		return Task{}, ErrNotCancellable
	}
	return s.Transition(ctx, userID, role, id, Cancelled, "任务已取消")
}

func (s *Service) setRetryCache(parentID string, task Task) {
	s.retryMu.Lock()
	defer s.retryMu.Unlock()
	if s.retryCache == nil {
		s.retryCache = make(map[string]Task)
	}
	if len(s.retryCache) >= maxRetryCacheEntries {
		// Evict a batch of entries to keep memory bounded without scanning every call.
		removed := 0
		for k := range s.retryCache {
			delete(s.retryCache, k)
			removed++
			if removed >= maxRetryCacheEntries/4 {
				break
			}
		}
	}
	s.retryCache[parentID] = task
}

func (s *Service) Retry(ctx context.Context, userID, role, id string) (Task, error) {
	previous, err := s.Get(ctx, userID, role, id)
	if err != nil {
		return Task{}, err
	}
	if role != "admin" && previous.HostID != "" {
		if s.AccessibleHostIDs == nil {
			return Task{}, ErrDenied
		}
		hostIDs, accessErr := s.AccessibleHostIDs(ctx, userID, role)
		if accessErr != nil {
			return Task{}, accessErr
		}
		allowed := false
		for _, hostID := range hostIDs {
			if hostID == previous.HostID {
				allowed = true
				break
			}
		}
		if !allowed {
			return Task{}, ErrDenied
		}
	}
	if previous.Status != Failed && previous.Status != Cancelled && previous.Status != Interrupted {
		return Task{}, ErrInvalidTransition
	}
	// Hold retryMu ONLY for cache lookup + reservation creation so blocking
	// network/SSH retries never stall unrelated retries panel-wide.
	s.retryMu.Lock()
	if s.retryCache == nil {
		s.retryCache = make(map[string]Task)
	}
	if cached, ok := s.retryCache[previous.ID]; ok {
		s.retryMu.Unlock()
		return cached, nil
	}
	if lookup, ok := s.Store.(retryLookup); ok {
		if existing, lookupErr := lookup.FindRetry(ctx, previous.ID, previous.UserID); lookupErr == nil && existing.ID != "" {
			s.retryCache[previous.ID] = existing
			s.retryMu.Unlock()
			return existing, nil
		}
	}
	s.mu.Lock()
	adapter := s.adapters[previous.Source]
	s.mu.Unlock()
	candidate, prepareErr := s.prepareCreate(Task{UserID: previous.UserID, Source: previous.Source, SourceID: previous.SourceID, HostID: previous.HostID, Name: previous.Name, RetryOf: previous.ID, Attempt: previous.Attempt + 1})
	if prepareErr != nil {
		s.retryMu.Unlock()
		return Task{}, prepareErr
	}
	// Software retries create the source task with the reserved child ID.
	// Bind that identity before workers can mirror progress or cancellation;
	// the parent remains the source of the retry parameters only.
	if candidate.Source == SourceSoftware {
		candidate.SourceID = candidate.ID
	}
	// Reserve the retry child before invoking any source executor. This is the
	// idempotency boundary for transfers, software, Docker and operations: a
	// second panel process observes the durable child and returns it without
	// repeating a remote mutation.
	reserved, reserveErr := s.createRetryReservation(ctx, candidate)
	if reserveErr != nil {
		if lookup, ok := s.Store.(retryLookup); ok {
			if existing, lookupErr := lookup.FindRetry(ctx, previous.ID, previous.UserID); lookupErr == nil && existing.ID != "" {
				s.retryCache[previous.ID] = existing
				s.retryMu.Unlock()
				return existing, nil
			}
		}
		s.retryMu.Unlock()
		return Task{}, reserveErr
	}
	s.retryMu.Unlock()

	finalizeRetry := func(retried Task) (Task, error) {
		origStatus := retried.Status
		origProgress := retried.Progress
		origMessage := retried.Message
		origError := retried.ErrorMessage
		if retried.ID != reserved.ID {
			retried.ID = reserved.ID
		}
		retried.RetryOf = previous.ID
		retried.Attempt = previous.Attempt + 1
		if metadata, ok := s.Store.(retryMetadataUpdater); ok {
			if updated, metadataErr := metadata.UpdateRetryMetadata(ctx, reserved.ID, retried.SourceID, retried.HostID, retried.Name); metadataErr == nil {
				retried = updated
			}
		}
		if updater, ok := s.Store.(retryUpdater); ok {
			updated, updateErr := updater.UpdateRetry(ctx, retried.ID, retried.RetryOf, retried.Attempt)
			if updateErr != nil {
				return updated, updateErr
			}
			retried = updated
		}
		// If the source adapter already transitioned the retry to running/terminal
		// (e.g. blueprint or drill), mirror that status onto the reserved child so
		// it does not stay stuck in queued.
		if origStatus != "" && origStatus != Queued && retried.Status == Queued {
			syncCopy := retried
			syncCopy.Status = origStatus
			syncCopy.Progress = origProgress
			syncCopy.Message = origMessage
			syncCopy.ErrorMessage = origError
			if synced, syncErr := s.SyncMirror(ctx, syncCopy); syncErr == nil {
				retried = synced
			}
		}
		s.setRetryCache(previous.ID, retried)
		return retried, nil
	}

	if adapter != nil {
		if retried, err := adapter.Retry(ctx, hosts.User{ID: userID, Role: role}, previous, reserved); err != nil {
			s.failRetryReservation(ctx, reserved, err)
			return Task{}, err
		} else if retried.ID != "" {
			return finalizeRetry(retried)
		}
	}
	if s != nil && s.RetrySource != nil {
		if retried, err := s.RetrySource(ctx, previous, reserved); err != nil {
			s.failRetryReservation(ctx, reserved, err)
			return Task{}, err
		} else if retried.ID != "" {
			return finalizeRetry(retried)
		}
	}
	return reserved, nil
}

func (s *Service) createRetryReservation(ctx context.Context, candidate Task) (Task, error) {
	if creator, ok := s.Store.(retryCreator); ok {
		created, err := creator.CreateRetry(ctx, candidate)
		if err == nil {
			s.retryCache[candidate.RetryOf] = created
			s.emit(ctx, LifecycleEvent{UserID: created.UserID, TaskID: created.ID, HostID: created.HostID, Source: created.Source, Status: created.Status, Progress: created.Progress, Created: true})
		}
		return created, err
	}
	created, err := s.Store.Create(ctx, candidate)
	if err == nil {
		s.retryCache[candidate.RetryOf] = created
		s.emit(ctx, LifecycleEvent{UserID: created.UserID, TaskID: created.ID, HostID: created.HostID, Source: created.Source, Status: created.Status, Progress: created.Progress, Created: true})
	}
	return created, err
}

func (s *Service) failRetryReservation(ctx context.Context, reserved Task, cause error) {
	if s == nil || reserved.ID == "" || s.Store == nil {
		return
	}
	message := "retry source failed"
	if cause != nil {
		message = redact(cause.Error())
	}
	// The source callback may return context.Canceled/deadline exceeded. Do
	// not reuse that request context for the durable failure write: otherwise a
	// cancelled HTTP request leaves a queued reservation that every later
	// retry incorrectly treats as already accepted.
	persistCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	failed, err := s.Transition(persistCtx, reserved.UserID, "admin", reserved.ID, Failed, message)
	if err != nil {
		// A source may have already persisted a terminal state. Never overwrite
		// it or claim success; the durable task remains the source of truth.
		return
	}
	// Update the in-process idempotency result as well as the durable row so a
	// subsequent request cannot keep returning the stale queued reservation.
	s.setRetryCache(reserved.RetryOf, failed)
}

// RecoverInterrupted scans durable active tasks. No task is silently resumed:
// each source adapter classifies the persisted checkpoint and either resumes
// through Task Center or marks the operation as interrupted/actionable.
func (s *Service) RecoverInterrupted(ctx context.Context) ([]Task, error) {
	return s.RecoverInterruptedAs(ctx, hosts.User{ID: "system", Role: "admin"})
}

// RecoverInterruptedAs carries the actor used by a controlled recovery run
// into source adapters. Adapters must recheck host access before resuming any
// remote write; the system actor is intentionally treated as non-resumable by
// backup/restore adapters when original ownership cannot be revalidated.
func (s *Service) RecoverInterruptedAs(ctx context.Context, actor hosts.User) ([]Task, error) {
	if s == nil || s.Store == nil {
		return nil, ErrInvalidTask
	}
	statuses := []Status{Queued, Running, Paused, Cancelling}
	pending := []Task{}
	seen := map[string]struct{}{}
	for _, status := range statuses {
		const pageSize = 100
		for offset := 0; ; {
			items, total, err := s.Store.List(ctx, Filter{Status: status, Limit: pageSize, Offset: offset})
			if err != nil {
				return pending, err
			}
			for _, item := range items {
				if _, exists := seen[item.ID]; exists {
					continue
				}
				seen[item.ID] = struct{}{}
				pending = append(pending, item)
			}
			if len(items) == 0 || total <= offset+len(items) || len(items) < pageSize {
				break
			}
			offset += len(items)
		}
	}
	result := []Task{}
	var errs []error
	for _, item := range pending {
		if s.SourceActive != nil && s.SourceActive(item) {
			continue
		}
		var err error
		s.mu.Lock()
		adapter := s.adapters[item.Source]
		s.mu.Unlock()
		var updated Task
		if adapter != nil {
			updated, err = adapter.RecoverInterrupted(ctx, actor, item)
		} else {
			updated, err = s.Transition(ctx, item.UserID, "admin", item.ID, Interrupted, "任务在系统重启期间中断")
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("task %s: %w", item.ID, err))
			continue
		}
		if adapter != nil && updated.ID != "" {
			// Recovery adapters may only classify the source row. Persist the
			// resulting projection as well so a previously stale mirror cannot
			// remain queued after restart.
			mirrored, mirrorErr := s.SyncMirror(ctx, updated)
			if mirrorErr != nil {
				errs = append(errs, fmt.Errorf("task %s mirror: %w", item.ID, mirrorErr))
				continue
			}
			updated = mirrored
		}
		result = append(result, updated)
	}
	return result, errors.Join(errs...)
}

func (s *Service) AddLog(ctx context.Context, userID, role, id, stream, message string) error {
	if _, err := s.Get(ctx, userID, role, id); err != nil {
		return err
	}
	return s.Store.AddLog(ctx, id, stream, redact(message), s.now())
}

func (s *Service) Logs(ctx context.Context, userID, role, id string, after, limit int) ([]Log, error) {
	if _, err := s.Get(ctx, userID, role, id); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	return s.Store.Logs(ctx, id, after, limit)
}

// Prune removes only terminal tasks older than the explicit cutoff. Running,
// queued, paused and cancelling tasks are never candidates. DryRun reports
// the same bounded candidate set without mutating the database.
func (s *Service) Prune(ctx context.Context, policy RetentionPolicy) (RetentionReport, error) {
	if s == nil || s.Store == nil {
		return RetentionReport{}, ErrUnavailable
	}
	if policy.KeepFor <= 0 || policy.KeepFor > 10*365*24*time.Hour {
		return RetentionReport{}, ErrInvalidRetention
	}
	if policy.BatchSize <= 0 || policy.BatchSize > 1000 {
		policy.BatchSize = 100
	}
	store, ok := s.Store.(retentionStore)
	if !ok {
		return RetentionReport{}, ErrUnavailable
	}
	return store.Prune(ctx, s.now().Add(-policy.KeepFor), policy.BatchSize, policy.DryRun)
}

// Summary returns KPI counts, success rate, duration percentiles and top
// failing sources/hosts scoped to the caller's permissions and filter.
func (s *Service) Summary(ctx context.Context, userID, role string, filter Filter) (Summary, error) {
	if s == nil || s.Store == nil {
		return Summary{}, ErrUnavailable
	}
	if role != "admin" {
		filter.UserID = userID
		if filter.HostID == "" && s.AccessibleHostIDs != nil {
			hostIDs, err := s.AccessibleHostIDs(ctx, userID, role)
			if err != nil {
				return Summary{}, err
			}
			filter.HostIDs = hostIDs
		}
	}
	if store, ok := s.Store.(summaryStore); ok {
		return store.Summary(ctx, filter, s.now())
	}
	return Summary{TopFailingSources: []SummaryBucket{}, TopFailingHosts: []SummaryBucket{}}, nil
}

// Delete permanently removes a terminal task owned by the caller (or any
// terminal task for admins). Active tasks must be cancelled first.
func (s *Service) Delete(ctx context.Context, userID, role, id string) error {
	if s == nil || s.Store == nil {
		return ErrUnavailable
	}
	task, err := s.Get(ctx, userID, role, id)
	if err != nil {
		return err
	}
	if !task.Terminal() {
		return ErrInvalidTransition
	}
	store, ok := s.Store.(deleteStore)
	if !ok {
		return ErrUnavailable
	}
	return store.Delete(ctx, id)
}

// Pause transitions a running task to paused. If the source adapter implements
// PausableSourceAdapter, it delegates to the adapter first.
func (s *Service) Pause(ctx context.Context, userID, role, id string) (Task, error) {
	if s == nil || s.Store == nil {
		return Task{}, ErrUnavailable
	}
	current, err := s.Get(ctx, userID, role, id)
	if err != nil {
		return Task{}, err
	}
	if current.Status != Running {
		return Task{}, ErrInvalidTransition
	}
	s.mu.Lock()
	adapter := s.adapters[current.Source]
	s.mu.Unlock()
	if pausable, ok := adapter.(PausableSourceAdapter); ok {
		return pausable.Pause(ctx, current)
	}
	return s.Transition(ctx, userID, role, id, Paused, "任务已暂停")
}

// Resume transitions a paused task back to running. If the source adapter
// implements PausableSourceAdapter, it delegates to the adapter first.
func (s *Service) Resume(ctx context.Context, userID, role, id string) (Task, error) {
	if s == nil || s.Store == nil {
		return Task{}, ErrUnavailable
	}
	current, err := s.Get(ctx, userID, role, id)
	if err != nil {
		return Task{}, err
	}
	if current.Status != Paused {
		return Task{}, ErrInvalidTransition
	}
	s.mu.Lock()
	adapter := s.adapters[current.Source]
	s.mu.Unlock()
	if pausable, ok := adapter.(PausableSourceAdapter); ok {
		return pausable.Resume(ctx, current)
	}
	return s.Transition(ctx, userID, role, id, Running, "任务已恢复")
}

// StartWatchdog periodically recovers expired leases and marks abandoned
// running/cancelling tasks (no update for staleTimeout and not active in this
// process) as interrupted so zombie tasks cannot stay stuck forever.
func (s *Service) StartWatchdog(ctx context.Context, interval, staleTimeout time.Duration) {
	if s == nil || s.Store == nil {
		return
	}
	if interval <= 0 {
		interval = 2 * time.Minute
	}
	if staleTimeout <= 0 {
		staleTimeout = 2 * time.Hour
	}
	if ctx == nil {
		ctx = s.workerLifecycle()
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				checkCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
				_, _ = s.CheckStaleTasks(checkCtx, staleTimeout)
				cancel()
			}
		}
	}()
}

// CheckStaleTasks runs a single watchdog pass: recovers expired leases if the
// store supports leases, and transitions abandoned running/cancelling tasks
// whose updated_at is older than staleTimeout to Interrupted.
func (s *Service) CheckStaleTasks(ctx context.Context, staleTimeout time.Duration) (int, error) {
	if s == nil || s.Store == nil {
		return 0, ErrUnavailable
	}
	healed := 0
	now := s.now()
	if leaseStore, ok := s.Store.(LeaseStore); ok {
		if recovered, err := leaseStore.RecoverExpiredLeases(ctx, now); err == nil && recovered > 0 {
			healed += int(recovered)
		}
	}
	if staleTimeout <= 0 {
		return healed, nil
	}
	cutoff := now.Add(-staleTimeout)
	var errs []error
	for _, status := range []Status{Running, Cancelling} {
		items, _, err := s.Store.List(ctx, Filter{Status: status, Limit: 100})
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, item := range items {
			timedOut := item.TimeoutSeconds > 0 && !item.StartedAt.IsZero() && now.Sub(item.StartedAt) > time.Duration(item.TimeoutSeconds)*time.Second
			if !timedOut && (item.UpdatedAt.IsZero() || item.UpdatedAt.After(cutoff)) {
				continue
			}
			s.mu.Lock()
			_, locallyRunning := s.running[item.ID]
			s.mu.Unlock()
			if locallyRunning && !timedOut {
				continue
			}
			if !timedOut && s.SourceActive != nil && s.SourceActive(item) {
				continue
			}
			if timedOut {
				s.CancelExecution(item.ID)
			}
			if _, err := s.Transition(ctx, item.UserID, "admin", item.ID, Interrupted, "任务执行超时或已失去响应，已自动标记为中断"); err != nil {
				errs = append(errs, err)
				continue
			}
			healed++
		}
	}
	return healed, errors.Join(errs...)
}

var (
	redactPEMPattern        = regexp.MustCompile(`(?is)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?(?:-----END [A-Z0-9 ]*PRIVATE KEY-----|$)`)
	redactAuthHeaderPattern = regexp.MustCompile(`(?i)\b(authorization\s*[:=]\s*(?:bearer|basic|token)\s+)([^\s"';]+)`)
	redactURLCredsPattern   = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^/\s:@]+:)([^/\s@]+)(@)`)
	redactKVPattern         = regexp.MustCompile(`(?i)\b(password|passwd|token|credential|private_key|private[\s_-]key|secret|authorization|api[\s_-]?key)\s*([:=])\s*("[^"]*"|'[^']*'|[^\s&,;]+)`)
	redactFlagPattern       = regexp.MustCompile(`(?i)(--?(?:password|passwd|token|secret|api-key|apikey)\s+)("[^"]*"|'[^']*'|[^\s]+)`)
)

func redact(value string) string {
	value = strings.ReplaceAll(value, "\r", "")
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return value
	}
	if redactPEMPattern.MatchString(value) {
		value = redactPEMPattern.ReplaceAllString(value, "[REDACTED]")
	}
	if redactAuthHeaderPattern.MatchString(value) {
		value = redactAuthHeaderPattern.ReplaceAllString(value, "${1}[REDACTED]")
	}
	if redactURLCredsPattern.MatchString(value) {
		value = redactURLCredsPattern.ReplaceAllString(value, "${1}[REDACTED]${3}")
	}
	if loc := redactKVPattern.FindStringIndex(trimmed); loc != nil {
		// When the entire line is a single secret assignment (e.g. "API_KEY=hidden"
		// or "api key: hidden"), collapse to "[REDACTED]" to keep exact compatibility.
		if loc[0] == 0 && loc[1] == len(trimmed) {
			return "[REDACTED]"
		}
		value = redactKVPattern.ReplaceAllString(value, "${1}${2}[REDACTED]")
	}
	if redactFlagPattern.MatchString(value) {
		value = redactFlagPattern.ReplaceAllString(value, "${1}[REDACTED]")
	}
	if len(value) > 16<<10 {
		return value[:16<<10]
	}
	return value
}
