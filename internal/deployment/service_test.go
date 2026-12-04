package deployment

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	pluginregistry "github.com/dapenginfo/server-panel-v4/internal/plugin"
	_ "modernc.org/sqlite"
)

type fakeHostReader struct{ host hosts.Host }

func (f fakeHostReader) AuthorizeHost(_ hosts.User, id string) (hosts.Host, error) {
	if id != f.host.ID {
		return hosts.Host{}, hosts.ErrDenied
	}
	return f.host, nil
}

type fakePluginReader struct{}

func (fakePluginReader) Get(context.Context, string) (pluginregistry.Plugin, error) {
	return pluginregistry.Plugin{ID: PluginID, Enabled: true}, nil
}

type fakeAudit struct {
	mu     sync.Mutex
	events []audit.Event
}

func (f *fakeAudit) Record(_ context.Context, event audit.Event) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, event)
	return nil
}

func (f *fakeAudit) eventCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.events)
}

type fakeExecutor struct {
	mu                    sync.Mutex
	failInstall           bool
	installed, rolledBack bool
}

func (f *fakeExecutor) Install(_ context.Context, _ hosts.User, _ hosts.Host, _ Manifest, _ string, _ func(string, string) error) error {
	f.mu.Lock()
	f.installed = true
	f.mu.Unlock()
	if f.failInstall {
		return errors.New("install failed")
	}
	return nil
}
func (f *fakeExecutor) Health(context.Context, hosts.User, hosts.Host, Manifest, string, func(string, string) error) error {
	return nil
}
func (f *fakeExecutor) Rollback(_ context.Context, _ hosts.User, _ hosts.Host, _ Manifest, _ string, _ func(string, string) error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rolledBack = true
	return nil
}

func (f *fakeExecutor) snapshot() (installed, rolledBack bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.installed, f.rolledBack
}

func newTestService(executor Executor, recorder audit.Recorder) *Service {
	return NewService(fakeHostReader{host: hosts.Host{ID: "host-a", OS: "Ubuntu 24.04", ConnectionMode: "agent", Enabled: true}}, fakePluginReader{}, NewMemoryStore(), StaticEnvironmentDetector{OS: "ubuntu", OSVersion: "24.04", PackageManager: "apt"}, executor, recorder)
}

func waitTask(t *testing.T, store Store, id string) Task {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		value, err := store.Get(context.Background(), id)
		if err == nil && (value.Status == Completed || value.Status == Failed || value.Status == Cancelled) {
			return value
		}
		time.Sleep(time.Millisecond * 10)
	}
	t.Fatalf("task %s did not reach a terminal state", id)
	return Task{}
}

type blockingExecutor struct {
	started  chan struct{}
	rollback chan struct{}
}

// structuredRollbackExecutor exercises the persisted per-step rollback path.
// SQLite uses optimistic concurrency, so every report must advance the task
// version returned by Store.Update before the next report is written.
type structuredRollbackExecutor struct{ fakeExecutor }

func (e *structuredRollbackExecutor) RollbackSteps(_ context.Context, _ hosts.User, _ hosts.Host, task Task, _ func(string, string) error, report func(RollbackStep) error) error {
	for _, step := range task.RollbackSteps {
		step.Status = StepSkipped
		step.Result = "test"
		if err := report(step); err != nil {
			return err
		}
	}
	return nil
}

func (e *blockingExecutor) Install(ctx context.Context, _ hosts.User, _ hosts.Host, _ Manifest, _ string, _ func(string, string) error) error {
	close(e.started)
	<-ctx.Done()
	return ctx.Err()
}

func (e *blockingExecutor) Health(context.Context, hosts.User, hosts.Host, Manifest, string, func(string, string) error) error {
	return nil
}

func (e *blockingExecutor) Rollback(context.Context, hosts.User, hosts.Host, Manifest, string, func(string, string) error) error {
	close(e.rollback)
	return nil
}

func TestManifestCatalogIsDeclarative(t *testing.T) {
	items := Catalog()
	if len(items) < 2 {
		t.Fatalf("expected deployment catalog, got %d", len(items))
	}
	for _, item := range items {
		if err := item.Validate(); err != nil {
			t.Fatalf("manifest %s invalid: %v", item.ID, err)
		}
	}
	if _, err := ParseManifest([]byte("id: bad\nname: bad\nversion: 1\ninstall:\n  mode: native-package\n  software: nginx\n  version: system\n  command: rm -rf /\n")); err == nil {
		t.Fatal("unsafe manifest was accepted")
	}
}

func TestQueuedDeploymentFailsClosedWhenHostConnectionModeChanges(t *testing.T) {
	store := NewMemoryStore()
	executor := &fakeExecutor{}
	service := NewService(
		fakeHostReader{host: hosts.Host{ID: "host-a", OS: "Ubuntu 24.04", ConnectionMode: "direct", Enabled: true}},
		fakePluginReader{}, store,
		StaticEnvironmentDetector{OS: "ubuntu", OSVersion: "24.04", PackageManager: "apt"},
		executor, nil,
	)
	admin := hosts.User{ID: "admin", Role: "admin"}
	task, err := service.Create(context.Background(), admin, "compose-demo-agent", "host-a", true)
	if err != nil {
		t.Fatal(err)
	}
	if task.PreState.ConnectionMode != "direct" {
		t.Fatalf("created task did not pin its authorized connection mode: %+v", task.PreState)
	}
	service.Hosts = fakeHostReader{host: hosts.Host{ID: "host-a", OS: "Ubuntu 24.04", ConnectionMode: "agent", Enabled: true}}
	if _, err = service.Start(context.Background(), admin, task.ID); err != nil {
		t.Fatal(err)
	}
	finished := waitTask(t, store, task.ID)
	installed, _ := executor.snapshot()
	if finished.Status != Failed || installed {
		t.Fatalf("deployment changed transport without failing closed: status=%s installed=%t error=%q", finished.Status, installed, finished.Error)
	}
}

func TestLegacyDeploymentModeDefaultsToAgent(t *testing.T) {
	legacy := Task{PreState: initialPreState(Manifest{})}
	if err := requireTaskConnectionMode(legacy, hosts.Host{ConnectionMode: "direct"}); !errors.Is(err, ErrConnectionModeChanged) {
		t.Fatalf("legacy task mode error = %v, want %v", err, ErrConnectionModeChanged)
	}
	if err := requireTaskConnectionMode(legacy, hosts.Host{ConnectionMode: "agent"}); err != nil {
		t.Fatalf("legacy Agent task should retain its original route: %v", err)
	}
}

func TestDeploymentRunsAndRecordsAudit(t *testing.T) {
	recorder := &fakeAudit{}
	executor := &fakeExecutor{}
	service := newTestService(executor, recorder)
	task, err := service.Create(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "nginx-agent", "host-a", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Start(context.Background(), hosts.User{ID: "admin", Role: "admin"}, task.ID); err != nil {
		t.Fatal(err)
	}
	terminal := waitTask(t, service.Store, task.ID)
	installed, rolledBack := executor.snapshot()
	if terminal.Status != Completed || terminal.Progress != 100 || !installed || rolledBack {
		t.Fatalf("unexpected completed task: %+v", terminal)
	}
	if recorder.eventCount() == 0 {
		t.Fatal("deployment lifecycle was not audited")
	}
}

func TestDeploymentFailureAutomaticallyRollsBack(t *testing.T) {
	executor := &fakeExecutor{failInstall: true}
	service := newTestService(executor, nil)
	task, err := service.Create(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "nginx-agent", "host-a", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Start(context.Background(), hosts.User{ID: "admin", Role: "admin"}, task.ID); err != nil {
		t.Fatal(err)
	}
	terminal := waitTask(t, service.Store, task.ID)
	_, rolledBack := executor.snapshot()
	if terminal.Status != Failed || terminal.RollbackAvailable || !rolledBack {
		t.Fatalf("automatic rollback did not complete: %+v", terminal)
	}
}

func TestStructuredRollbackPersistsAllStepReportsWithSQLiteCAS(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := NewService(
		fakeHostReader{host: hosts.Host{ID: "host-a", OS: "Ubuntu 24.04", ConnectionMode: "agent", Enabled: true}},
		fakePluginReader{},
		NewSQLiteStore(db),
		StaticEnvironmentDetector{OS: "ubuntu", OSVersion: "24.04", PackageManager: "apt"},
		&structuredRollbackExecutor{fakeExecutor: fakeExecutor{failInstall: true}},
		nil,
	)
	task, err := service.Create(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "nginx-agent", "host-a", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Start(context.Background(), hosts.User{ID: "admin", Role: "admin"}, task.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	terminal, getErr := service.Store.Get(context.Background(), task.ID)
	if getErr != nil {
		t.Fatal(getErr)
	}
	if terminal.Status != Failed || terminal.Phase != "failed" {
		t.Fatalf("structured rollback did not reach terminal failure: %+v", terminal)
	}
	if len(terminal.RollbackSteps) == 0 {
		t.Fatal("rollback steps were not persisted")
	}
	for _, step := range terminal.RollbackSteps {
		if step.Status != StepSkipped {
			t.Fatalf("rollback step %s was not persisted: %+v", step.ID, terminal.RollbackSteps)
		}
	}
}

func TestDeploymentRequiresAdminAndConfirmation(t *testing.T) {
	service := newTestService(&fakeExecutor{}, nil)
	if _, err := service.Create(context.Background(), hosts.User{ID: "member", Role: "member"}, "nginx-agent", "host-a", true); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("expected permission denial, got %v", err)
	}
	if _, err := service.Create(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "nginx-agent", "host-a", false); !errors.Is(err, ErrConfirmation) {
		t.Fatalf("expected confirmation error, got %v", err)
	}
}

func TestDeploymentCancellationCleansUpAndBecomesTerminal(t *testing.T) {
	executor := &blockingExecutor{started: make(chan struct{}), rollback: make(chan struct{})}
	service := newTestService(executor, nil)
	admin := hosts.User{ID: "admin", Role: "admin"}
	task, err := service.Create(context.Background(), admin, "nginx-agent", "host-a", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Start(context.Background(), admin, task.ID); err != nil {
		t.Fatal(err)
	}
	<-executor.started
	if _, err = service.Cancel(context.Background(), admin, task.ID); err != nil {
		t.Fatal(err)
	}
	terminal := waitTask(t, service.Store, task.ID)
	if terminal.Status != Cancelled || terminal.Phase != "cancelled" || terminal.RollbackAvailable {
		t.Fatalf("unexpected cancelled task: %+v", terminal)
	}
	select {
	case <-executor.rollback:
	case <-time.After(time.Second):
		t.Fatal("cancellation did not invoke cleanup rollback")
	}
}

func TestDeploymentRetryCreatesIsolatedAttempt(t *testing.T) {
	executor := &fakeExecutor{failInstall: true}
	service := newTestService(executor, nil)
	admin := hosts.User{ID: "admin", Role: "admin"}
	task, err := service.Create(context.Background(), admin, "nginx-agent", "host-a", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Start(context.Background(), admin, task.ID); err != nil {
		t.Fatal(err)
	}
	_ = waitTask(t, service.Store, task.ID)
	retry, err := service.Retry(context.Background(), admin, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if retry.Status != Pending || retry.RetryOf != task.ID || retry.Attempt != 2 || retry.ID == task.ID {
		t.Fatalf("unexpected retry task: %+v", retry)
	}
	if _, err = service.Retry(context.Background(), hosts.User{ID: "member", Role: "member"}, task.ID); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("member retry error = %v, want permission denial", err)
	}
}
