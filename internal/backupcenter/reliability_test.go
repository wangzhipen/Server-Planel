package backupcenter

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

type reliabilityTaskStore struct {
	mu    sync.Mutex
	tasks map[string]taskcenter.Task
	logs  map[string][]taskcenter.Log
}

func newReliabilityTaskStore() *reliabilityTaskStore {
	return &reliabilityTaskStore{tasks: map[string]taskcenter.Task{}, logs: map[string][]taskcenter.Log{}}
}

func (s *reliabilityTaskStore) Create(_ context.Context, item taskcenter.Task) (taskcenter.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tasks[item.ID] = item
	return item, nil
}
func (s *reliabilityTaskStore) Get(_ context.Context, id string) (taskcenter.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.tasks[id]
	if !ok {
		return taskcenter.Task{}, taskcenter.ErrNotFound
	}
	return item, nil
}
func (s *reliabilityTaskStore) List(_ context.Context, filter taskcenter.Filter) ([]taskcenter.Task, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	items := []taskcenter.Task{}
	for _, item := range s.tasks {
		if filter.UserID != "" && item.UserID != filter.UserID || filter.Source != "" && item.Source != filter.Source || filter.Status != "" && item.Status != filter.Status {
			continue
		}
		items = append(items, item)
	}
	return items, len(items), nil
}
func (s *reliabilityTaskStore) Transition(_ context.Context, id string, status taskcenter.Status, message string, now time.Time) (taskcenter.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.tasks[id]
	if !ok {
		return taskcenter.Task{}, taskcenter.ErrNotFound
	}
	if !taskcenter.CanTransition(item.Status, status) {
		return taskcenter.Task{}, taskcenter.ErrInvalidTransition
	}
	item.Status, item.Message, item.UpdatedAt = status, message, now
	if status == taskcenter.Running && item.StartedAt.IsZero() {
		item.StartedAt = now
	}
	if status == taskcenter.Success || status == taskcenter.Failed || status == taskcenter.Cancelled || status == taskcenter.Interrupted {
		item.FinishedAt = now
	}
	s.tasks[id] = item
	return item, nil
}
func (s *reliabilityTaskStore) RequestCancel(_ context.Context, id string, now time.Time) (taskcenter.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.tasks[id]
	if !ok {
		return taskcenter.Task{}, taskcenter.ErrNotFound
	}
	item.CancelRequested, item.UpdatedAt = true, now
	s.tasks[id] = item
	return item, nil
}
func (s *reliabilityTaskStore) UpdateRetry(_ context.Context, id, retryOf string, attempt int) (taskcenter.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.tasks[id]
	if !ok {
		return taskcenter.Task{}, taskcenter.ErrNotFound
	}
	item.RetryOf, item.Attempt = retryOf, attempt
	s.tasks[id] = item
	return item, nil
}
func (s *reliabilityTaskStore) AddLog(_ context.Context, id, stream, message string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.tasks[id]; !ok {
		return taskcenter.ErrNotFound
	}
	s.logs[id] = append(s.logs[id], taskcenter.Log{Sequence: len(s.logs[id]) + 1, Stream: stream, Message: message, CreatedAt: now})
	return nil
}
func (s *reliabilityTaskStore) Logs(_ context.Context, id string, after, limit int) ([]taskcenter.Log, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.tasks[id]; !ok {
		return nil, taskcenter.ErrNotFound
	}
	items := []taskcenter.Log{}
	for _, item := range s.logs[id] {
		if item.Sequence > after && len(items) < limit {
			items = append(items, item)
		}
	}
	return items, nil
}

type reliabilityDatabaseExecutor struct {
	mu       sync.Mutex
	calls    int
	started  chan struct{}
	block    bool
	failOnce bool
}

func (e *reliabilityDatabaseExecutor) Preflight(context.Context, hosts.User, Source) (map[string]string, error) {
	return map[string]string{"detail": "reliability fixture"}, nil
}
func (e *reliabilityDatabaseExecutor) Backup(ctx context.Context, _ hosts.User, _ Source, destination string) (DatabaseBackupResult, error) {
	e.mu.Lock()
	e.calls++
	call := e.calls
	block, fail := e.block, e.failOnce && call == 1
	e.mu.Unlock()
	data := []byte("CREATE TABLE reliability_fixture (value TEXT);\n")
	if err := os.WriteFile(destination, data, 0600); err != nil {
		return DatabaseBackupResult{}, err
	}
	if e.started != nil {
		select {
		case <-e.started:
		default:
			close(e.started)
		}
	}
	if block {
		<-ctx.Done()
		return DatabaseBackupResult{}, ctx.Err()
	}
	if fail {
		return DatabaseBackupResult{}, errors.New("connection reset by peer")
	}
	digest := sha256.Sum256(data)
	return DatabaseBackupResult{Size: int64(len(data)), Checksum: hex.EncodeToString(digest[:]), Format: "sql"}, nil
}
func (*reliabilityDatabaseExecutor) Restore(context.Context, hosts.User, Source, string, string) error {
	return nil
}
func (*reliabilityDatabaseExecutor) VerifyRestore(context.Context, hosts.User, Source, string) error {
	return nil
}

func reliabilitySource() Source {
	return Source{ID: "reliability-source", Kind: SourceDatabase, Name: "reliability database", HostID: "host-1", Engine: "postgresql", Port: 5432, Database: "app", CredentialID: "credential-1"}
}

func waitTaskState(t *testing.T, service *taskcenter.Service, userID, id string, want taskcenter.Status) taskcenter.Task {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		item, err := service.Get(context.Background(), userID, "admin", id)
		if err == nil && item.Status == want {
			return item
		}
		time.Sleep(10 * time.Millisecond)
	}
	item, _ := service.Get(context.Background(), userID, "admin", id)
	t.Fatalf("task %s did not reach %s: %#v", id, want, item)
	return taskcenter.Task{}
}

func waitBackupJob(t *testing.T, repository *MemoryRepository, id string, want ArtifactState) BackupJob {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		job, err := repository.GetBackupJob(context.Background(), id)
		if err == nil && job.State == want {
			return job
		}
		time.Sleep(10 * time.Millisecond)
	}
	job, _ := repository.GetBackupJob(context.Background(), id)
	t.Fatalf("backup job %s did not reach %s: %#v", id, want, job)
	return BackupJob{}
}

func TestAsyncBackupCancelStopsChildAndCleansPartialArtifact(t *testing.T) {
	root := t.TempDir()
	repository := NewMemoryRepository(filepath.Join(root, "storage"))
	tasks := taskcenter.NewService(newReliabilityTaskStore())
	executor := &reliabilityDatabaseExecutor{started: make(chan struct{}), block: true}
	service := NewService(repository, filepath.Join(root, "storage"), []string{root}, tasks)
	service.DatabaseExecutor = executor
	actor := hosts.User{ID: "admin", Role: "admin"}
	source := reliabilitySource()
	plan, err := service.PlanBackupAs(context.Background(), actor, PreflightRequest{Source: source, StorageID: "local"})
	if err != nil || !plan.CanExecute {
		t.Fatalf("plan=%#v err=%v", plan, err)
	}
	item, task, err := service.CreateBackup(context.Background(), actor, CreateRequest{Source: source, PlanID: plan.ID, StorageID: "local", Confirm: true, IdempotencyKey: "cancel-once"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-executor.started:
	case <-time.After(2 * time.Second):
		t.Fatal("database child executor did not start")
	}
	if _, err := tasks.Cancel(context.Background(), actor.ID, actor.Role, task.ID); err != nil {
		t.Fatal(err)
	}
	waitTaskState(t, tasks, actor.ID, task.ID, taskcenter.Cancelled)
	job := waitBackupJob(t, repository, mustBackupJobID(t, task), ArtifactCancelled)
	if job.CleanupWarning != "" {
		t.Fatalf("unexpected cleanup warning: %#v", job)
	}
	stored, err := repository.GetArtifact(context.Background(), item.ID)
	if err != nil || stored.State != ArtifactCancelled {
		t.Fatalf("artifact=%#v err=%v", stored, err)
	}
	if _, err := os.Stat(stored.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("partial artifact still exists: path=%s err=%v", stored.Path, err)
	}
}

func TestAsyncBackupRetryCreatesNewAttemptAndPreservesFailure(t *testing.T) {
	root := t.TempDir()
	repository := NewMemoryRepository(filepath.Join(root, "storage"))
	tasks := taskcenter.NewService(newReliabilityTaskStore())
	executor := &reliabilityDatabaseExecutor{failOnce: true}
	service := NewService(repository, filepath.Join(root, "storage"), []string{root}, tasks)
	service.DatabaseExecutor = executor
	actor := hosts.User{ID: "admin", Role: "admin"}
	source := reliabilitySource()
	plan, err := service.PlanBackupAs(context.Background(), actor, PreflightRequest{Source: source, StorageID: "local"})
	if err != nil || !plan.CanExecute {
		t.Fatalf("plan=%#v err=%v", plan, err)
	}
	first, task, err := service.CreateBackup(context.Background(), actor, CreateRequest{Source: source, PlanID: plan.ID, StorageID: "local", Confirm: true, IdempotencyKey: "retry-first"})
	if err != nil {
		t.Fatal(err)
	}
	failedTask := waitTaskState(t, tasks, actor.ID, task.ID, taskcenter.Failed)
	failedJob := waitBackupJob(t, repository, mustBackupJobID(t, task), ArtifactFailed)
	if failedJob.FailureCategory != FailureTransient || !failedJob.Retryable {
		t.Fatalf("failure classification=%#v", failedJob)
	}
	retried, err := tasks.Retry(context.Background(), actor.ID, actor.Role, failedTask.ID)
	if err != nil {
		t.Fatal(err)
	}
	successTask := waitTaskState(t, tasks, actor.ID, retried.ID, taskcenter.Success)
	newJob := waitBackupJob(t, repository, mustBackupJobID(t, successTask), ArtifactSucceeded)
	if newJob.Attempt != 2 || newJob.RetryOf != failedJob.ID || newJob.ID == failedJob.ID {
		t.Fatalf("retry metadata new=%#v old=%#v", newJob, failedJob)
	}
	old, _ := repository.GetArtifact(context.Background(), first.ID)
	if old.State != ArtifactFailed {
		t.Fatalf("old artifact mutated during retry: %#v", old)
	}
}

func TestAsyncBackupIdempotencyReturnsSameAttempt(t *testing.T) {
	root := t.TempDir()
	repository := NewMemoryRepository(filepath.Join(root, "storage"))
	tasks := taskcenter.NewService(newReliabilityTaskStore())
	service := NewService(repository, filepath.Join(root, "storage"), []string{root}, tasks)
	service.DatabaseExecutor = &reliabilityDatabaseExecutor{}
	actor := hosts.User{ID: "admin", Role: "admin"}
	source := reliabilitySource()
	plan, err := service.PlanBackupAs(context.Background(), actor, PreflightRequest{Source: source, StorageID: "local"})
	if err != nil || !plan.CanExecute {
		t.Fatalf("plan=%#v err=%v", plan, err)
	}
	first, firstTask, err := service.CreateBackup(context.Background(), actor, CreateRequest{Source: source, PlanID: plan.ID, StorageID: "local", Confirm: true, IdempotencyKey: "same-attempt"})
	if err != nil {
		t.Fatal(err)
	}
	second, secondTask, err := service.CreateBackup(context.Background(), actor, CreateRequest{Source: source, PlanID: plan.ID, StorageID: "local", Confirm: true, IdempotencyKey: "same-attempt"})
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != second.ID || firstTask.ID != secondTask.ID {
		t.Fatalf("idempotency created duplicate attempt: first=%#v/%#v second=%#v/%#v", first, firstTask, second, secondTask)
	}
	job, err := repository.GetBackupJob(context.Background(), mustBackupJobID(t, firstTask))
	if err != nil || job.Attempt != 1 || job.RetryOf != "" {
		t.Fatalf("idempotent job metadata=%#v err=%v", job, err)
	}
	waitTaskState(t, tasks, actor.ID, firstTask.ID, taskcenter.Success)
}

func mustBackupJobID(t *testing.T, task taskcenter.Task) string {
	t.Helper()
	source, err := taskcenter.DecodeBackupSource(task.SourceID)
	if err != nil || source.BackupJobID == "" {
		t.Fatalf("task source=%s err=%v", task.SourceID, err)
	}
	return source.BackupJobID
}

func TestRestoreFailureDecisionDoesNotBlindlyRetryMutation(t *testing.T) {
	if got := restoreFailure(errors.New("connection reset"), RestorePreparing, ""); got.RecoveryAction != RecoveryRetry || !got.Retryable {
		t.Fatalf("pre-mutation recovery=%#v", got)
	}
	if got := restoreFailure(errors.New("connection reset"), RestoreRestoring, "safety-1"); got.RecoveryAction != RecoveryRollback || got.Retryable {
		t.Fatalf("post-mutation recovery=%#v", got)
	}
	if got := restoreFailure(ErrChecksum, RestoreRestoring, "safety-1"); got.RecoveryAction != RecoveryNone || got.Retryable {
		t.Fatalf("corruption recovery=%#v", got)
	}
	if got := restoreFailure(errors.New("connection reset"), RestoreRestoring, ""); got.RecoveryAction != RecoveryManualIntervention || got.Retryable {
		t.Fatalf("no-safety recovery=%#v", got)
	}
}

func TestRestoreRestartRecoveryDecisionUsesCheckpointAndSafetyArtifact(t *testing.T) {
	preMutation := RestoreJob{State: RestorePreparing, Checkpoint: CheckpointValidated}
	if got := restoreRecoveryDecision(preMutation); got.RecoveryAction != RecoveryRetry || !got.Retryable {
		t.Fatalf("pre-mutation restart decision=%#v", got)
	}
	mutated := RestoreJob{State: RestoreInterrupted, Checkpoint: CheckpointFilesRestored, SafetyArtifactID: "safety-1"}
	if got := restoreRecoveryDecision(mutated); got.RecoveryAction != RecoveryRollback || got.Retryable {
		t.Fatalf("mutated restart decision=%#v", got)
	}
	rollback := RestoreJob{State: RestoreRollingBack, Checkpoint: CheckpointRollbackStarted, SafetyArtifactID: "safety-1"}
	if got := restoreRecoveryDecision(rollback); got.RecoveryAction != RecoveryManualIntervention || got.Retryable {
		t.Fatalf("rollback restart decision=%#v", got)
	}
}
