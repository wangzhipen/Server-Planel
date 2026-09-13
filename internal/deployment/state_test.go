package deployment

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/operations"
	"github.com/dapenginfo/server-panel-v4/internal/software"
	_ "modernc.org/sqlite"
)

type stateSoftwareExecutor struct {
	items []software.Installation
	tasks []software.Task
}

func (e *stateSoftwareExecutor) Execute(_ context.Context, _ hosts.User, _ hosts.Host, task software.Task, _ func(string, string) error) error {
	e.tasks = append(e.tasks, task)
	return nil
}

func (e *stateSoftwareExecutor) Inventory(context.Context, hosts.User, hosts.Host) ([]software.Installation, error) {
	return append([]software.Installation(nil), e.items...), nil
}

func TestPreStateCapture(t *testing.T) {
	manifest, ok := Find("nginx-agent")
	if !ok {
		t.Fatal("nginx manifest is missing")
	}
	manifest.Health.Service = ""
	native := &stateSoftwareExecutor{items: []software.Installation{{ID: "nginx", Installed: true, Version: "1.24.0"}}}
	executor := &AgentExecutor{Native: native}
	state, err := executor.CapturePreState(context.Background(), hosts.User{ID: "admin", Role: "admin"}, hosts.Host{ID: "host-a", ConnectionMode: "agent"}, manifest, "state-task")
	if err != nil {
		t.Fatal(err)
	}
	if !state.Package.Known || !state.Package.Existed || state.Package.Version != "1.24.0" {
		t.Fatalf("unexpected package pre-state: %+v", state.Package)
	}
	if len(state.Configuration) != 3 || len(state.Ports) != 0 {
		t.Fatalf("unexpected pre-state metadata: configuration=%v ports=%v", state.Configuration, state.Ports)
	}
}

func TestAppliedStepPersistence(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := NewSQLiteStore(db)
	task := Task{ID: "state-task", UserID: "admin", DeploymentID: "nginx-agent", DeploymentName: "Nginx", HostID: "host-a", Status: Installing, Phase: "installing", PreState: PreState{DeploymentType: "native-package", Package: PackageState{Known: true}}, RollbackSteps: []RollbackStep{{ID: "package-remove", Type: "package_installed", Executor: "native-package", Action: "remove_if_new", Order: 1, Status: StepPending}}}
	if _, err := store.Create(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	task, err = store.Get(context.Background(), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	task.AppliedSteps = []AppliedStep{{ID: "package-installed", Type: "package_installed", Executor: "native-package", Target: "nginx", Action: "install", Order: 1, Status: StepApplied}}
	if _, err = store.Update(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	stored, err := store.Get(context.Background(), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.AppliedSteps) != 1 || stored.AppliedSteps[0].Type != "package_installed" || !stored.PreState.Package.Known {
		t.Fatalf("state was not persisted: %+v", stored)
	}
}

func TestSQLiteStorePersistsStatusTransitionUsingReadVersion(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := NewSQLiteStore(db)
	task, err := store.Create(context.Background(), Task{ID: "transition-task", UserID: "admin", DeploymentID: "nginx-agent", DeploymentName: "Nginx", HostID: "host-a", Status: Pending, Phase: "queued"})
	if err != nil {
		t.Fatal(err)
	}
	task.Status, task.Phase, task.Progress, task.UpdatedAt = Checking, "checking", 5, task.UpdatedAt.Add(time.Second)
	updated, err := store.Update(context.Background(), task)
	if err != nil {
		t.Fatalf("status transition failed: %v", err)
	}
	if updated.Status != Checking || updated.Phase != "checking" || updated.Progress != 5 {
		t.Fatalf("unexpected transitioned task: %+v", updated)
	}
	stale := task
	stale.Status, stale.Phase, stale.UpdatedAt = Installing, "installing", stale.UpdatedAt.Add(2*time.Second)
	if _, err := store.Update(context.Background(), stale); !errors.Is(err, ErrTaskConflict) {
		t.Fatalf("stale transition error = %v, want %v", err, ErrTaskConflict)
	}
}

func TestSQLiteStoreForwardMigrationKeepsDeploymentTable(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE deployment_tasks (
id TEXT PRIMARY KEY, user_id TEXT NOT NULL, deployment_id TEXT NOT NULL,
deployment_name TEXT NOT NULL, host_id TEXT NOT NULL, status TEXT NOT NULL,
phase TEXT NOT NULL, progress INTEGER NOT NULL DEFAULT 0, error TEXT NOT NULL DEFAULT '',
rollback_available INTEGER NOT NULL DEFAULT 0, retry_of TEXT NOT NULL DEFAULT '',
attempt INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL, updated_at TEXT NOT NULL
); CREATE TABLE deployment_task_logs (id TEXT PRIMARY KEY, task_id TEXT NOT NULL, phase TEXT NOT NULL, message TEXT NOT NULL, level TEXT NOT NULL, created_at TEXT NOT NULL);`)
	if err != nil {
		t.Fatal(err)
	}
	store := NewSQLiteStore(db)
	var table string
	if err = db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='deployment_tasks'`).Scan(&table); err != nil || table != "deployment_tasks" {
		t.Fatalf("deployment table was not preserved: table=%q err=%v", table, err)
	}
	for _, column := range []string{"recovery_state", "pre_state", "applied_steps", "rollback_steps"} {
		var found string
		if err = db.QueryRow(`SELECT name FROM pragma_table_info('deployment_tasks') WHERE name=?`, column).Scan(&found); err != nil || found != column {
			t.Fatalf("migration did not add %s: found=%q err=%v", column, found, err)
		}
	}
	if _, err = store.Create(context.Background(), Task{ID: "forward-task", UserID: "admin", DeploymentID: "nginx-agent", DeploymentName: "Nginx", HostID: "host-a", Status: Pending, Phase: "queued"}); err != nil {
		t.Fatal(err)
	}
}

type stepRecordingExecutor struct {
	fakeExecutor
}

func (e *stepRecordingExecutor) InstallWithSteps(_ context.Context, _ hosts.User, _ hosts.Host, _ Manifest, _ string, _ func(string, string) error, report func(AppliedStep) error) error {
	if err := report(AppliedStep{ID: "package-installed", Type: "package_installed", Executor: "native-package", Target: "nginx", Action: "install"}); err != nil {
		return err
	}
	return errors.New("failure after applied step")
}

func TestAppliedStepIsPersistedBeforeFailureReturns(t *testing.T) {
	executor := &stepRecordingExecutor{}
	service := newTestService(executor, nil)
	admin := hosts.User{ID: "admin", Role: "admin"}
	task, err := service.Create(context.Background(), admin, "nginx-agent", "host-a", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Start(context.Background(), admin, task.ID); err != nil {
		t.Fatal(err)
	}
	terminal := waitTask(t, service.Store, task.ID)
	if terminal.Status != Failed || len(terminal.AppliedSteps) != 1 || terminal.AppliedSteps[0].Status != StepApplied {
		t.Fatalf("applied step was not durable before failure: %+v", terminal)
	}
}

func TestRollbackReverseOrder(t *testing.T) {
	manifest, _ := Find("compose-demo-agent")
	docker := &composeDockerFake{composeAvailable: true}
	files := &composeFilesFake{}
	executor := &AgentExecutor{Docker: docker, Files: files, ComposeRoots: []string{"/opt/server-panel/compose"}}
	task := Task{ID: "reverse-task", Manifest: manifest, PreState: PreState{DeploymentType: "docker-compose", Compose: ComposeState{Known: true, Existed: false}}, AppliedSteps: []AppliedStep{
		{ID: "directory-created", Type: "directory_created", Executor: "file", Action: "mkdir", Order: 0, Status: StepApplied},
		{ID: "compose-created", Type: "compose_created", Executor: "file", Action: "create", Order: 1, Status: StepApplied},
		{ID: "compose-started", Type: "compose_started", Executor: "compose", Action: "compose_up", Order: 2, Status: StepApplied},
	}, RollbackSteps: rollbackPlan(manifest, "reverse-task")}
	if err := executor.RollbackSteps(context.Background(), hosts.User{ID: "admin", Role: "admin"}, hosts.Host{ID: "host-a", ConnectionMode: "agent"}, task, nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(docker.requests) == 0 || docker.requests[len(docker.requests)-1].Action != "compose_down" || len(files.removeDirectory) != 1 || len(files.removeFile) != 1 {
		t.Fatalf("rollback did not execute in reverse order: requests=%+v directories=%+v fileOnly=%+v", docker.requests, files.removeDirectory, files.removeFile)
	}
}

func TestRollbackExecutorDispatch(t *testing.T) {
	native := &stateSoftwareExecutor{}
	executor := &AgentExecutor{Native: native}
	manifest, _ := Find("nginx-agent")
	task := Task{ID: "native-task", Manifest: manifest, PreState: PreState{DeploymentType: "native-package", Package: PackageState{Known: true, Existed: false}}, AppliedSteps: []AppliedStep{{ID: "package-installed", Type: "package_installed", Executor: "native-package", Order: 1, Status: StepApplied}}, RollbackSteps: rollbackPlan(manifest, "native-task")}
	if err := executor.RollbackSteps(context.Background(), hosts.User{ID: "admin", Role: "admin"}, hosts.Host{ID: "host-a", ConnectionMode: "agent"}, task, nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(native.tasks) != 1 || native.tasks[0].Operation != "uninstall" {
		t.Fatalf("native rollback was not dispatched to package executor: %+v", native.tasks)
	}
}

func TestNativeExistingPackageProtection(t *testing.T) {
	native := &stateSoftwareExecutor{}
	manifest, _ := Find("nginx-agent")
	err := (&NativePackageRollbackExecutor{Native: native}).Execute(context.Background(), hosts.User{ID: "admin", Role: "admin"}, hosts.Host{ID: "host-a", ConnectionMode: "agent"}, manifest, PackageState{Known: true, Existed: true, Version: "1.24"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(native.tasks) != 0 {
		t.Fatalf("existing package was incorrectly uninstalled: %+v", native.tasks)
	}
}

func TestNativeNewPackageRollback(t *testing.T) {
	native := &stateSoftwareExecutor{}
	manifest, _ := Find("nginx-agent")
	err := (&NativePackageRollbackExecutor{Native: native}).Execute(context.Background(), hosts.User{ID: "admin", Role: "admin"}, hosts.Host{ID: "host-a", ConnectionMode: "agent"}, manifest, PackageState{Known: true, Existed: false}, nil)
	if err != nil || len(native.tasks) != 1 || native.tasks[0].Operation != "uninstall" {
		t.Fatalf("new package was not rolled back: err=%v tasks=%+v", err, native.tasks)
	}
}

func TestLegacyNativeRollbackRefusesUnknownState(t *testing.T) {
	native := &stateSoftwareExecutor{}
	executor := &AgentExecutor{Native: native}
	manifest, _ := Find("nginx-agent")
	err := executor.Rollback(context.Background(), hosts.User{ID: "admin", Role: "admin"}, hosts.Host{ID: "host-a", ConnectionMode: "agent"}, manifest, "legacy-native", nil)
	if !errors.Is(err, ErrRollbackStateUnknown) {
		t.Fatalf("legacy native rollback error = %v, want ErrRollbackStateUnknown", err)
	}
	if len(native.tasks) != 0 {
		t.Fatalf("legacy rollback unexpectedly executed native task: %+v", native.tasks)
	}
}

type serviceOperatorFake struct{ requests []protocol.OperationRequest }

func (f *serviceOperatorFake) Run(_ context.Context, _ hosts.User, _ string, request protocol.OperationRequest) (operations.Result, error) {
	f.requests = append(f.requests, request)
	return operations.Result{Area: request.Area, Action: request.Action}, nil
}

func TestServiceStateRestore(t *testing.T) {
	operator := &serviceOperatorFake{}
	step := RollbackStep{ID: "service-restore", Executor: "service", Target: "nginx", Action: "restore_state"}
	err := (&ServiceRollbackExecutor{Operations: operator}).Execute(context.Background(), hosts.User{ID: "admin", Role: "admin"}, hosts.Host{ID: "host-a", ConnectionMode: "agent"}, step, ServiceState{Known: true, Existed: true, Running: true, Enabled: false}, nil)
	if err != nil || len(operator.requests) != 2 || operator.requests[0].Action != "start" || operator.requests[1].Action != "disable" {
		t.Fatalf("service state was not restored: err=%v requests=%+v", err, operator.requests)
	}
}

func TestServiceStateUnknownRefusesDestructiveRollback(t *testing.T) {
	err := (&ServiceRollbackExecutor{Operations: &serviceOperatorFake{}}).Execute(context.Background(), hosts.User{ID: "admin", Role: "admin"}, hosts.Host{ID: "host-a", ConnectionMode: "agent"}, RollbackStep{ID: "service-restore", Executor: "service", Target: "nginx", Action: "restore_state"}, ServiceState{}, nil)
	if !errors.Is(err, ErrRollbackStateUnknown) {
		t.Fatalf("unknown service state error = %v", err)
	}
}

func TestRollbackRetrySkipsCompletedStepAndRetriesFailedStep(t *testing.T) {
	planned := []RollbackStep{
		{ID: "service-restore", Type: "service_state", Executor: "service", Status: StepFailed},
		{ID: "package-remove", Type: "package_installed", Executor: "native-package", Status: StepSucceeded},
	}
	serviceIndex, ok := rollbackStepFor(AppliedStep{Type: "service_state", Status: StepApplied}, planned)
	if !ok || serviceIndex != 0 {
		t.Fatalf("failed service step was not selected for retry: index=%d ok=%v", serviceIndex, ok)
	}
	packageIndex, ok := rollbackStepFor(AppliedStep{Type: "package_installed", Status: StepApplied}, planned)
	if !ok || packageIndex != 1 {
		t.Fatalf("completed package step was not recognized: index=%d ok=%v", packageIndex, ok)
	}
	if planned[packageIndex].Status != StepSucceeded {
		t.Fatalf("completed package step lost its durable status: %+v", planned[packageIndex])
	}
}

func TestRollbackStepResultClearsPreviousFailure(t *testing.T) {
	step := rollbackStepResult(RollbackStep{Status: StepFailed, Result: "operation failed"}, nil)
	if step.Status != StepSucceeded || step.Result != "rollback completed" {
		t.Fatalf("successful rollback retained stale failure: %+v", step)
	}
}

type interruptedStructuredExecutor struct {
	fakeExecutor
	called bool
}

func (e *interruptedStructuredExecutor) RollbackSteps(_ context.Context, _ hosts.User, _ hosts.Host, _ Task, _ func(string, string) error, _ func(RollbackStep) error) error {
	e.called = true
	return nil
}

func TestInterruptedDeploymentRecovery(t *testing.T) {
	executor := &interruptedStructuredExecutor{}
	service := newTestService(executor, nil)
	admin := hosts.User{ID: "admin", Role: "admin"}
	task, err := service.Create(context.Background(), admin, "nginx-agent", "host-a", true)
	if err != nil {
		t.Fatal(err)
	}
	task.Status, task.Phase = Installing, "installing"
	task.AppliedSteps = []AppliedStep{{ID: "package-installed", Type: "package_installed", Executor: "native-package", Target: "nginx", Action: "install", Status: StepApplied}}
	if _, err = service.Store.Update(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	count, err := service.RecoverInterrupted(context.Background(), admin)
	if err != nil || count != 1 || !executor.called {
		t.Fatalf("interrupted task was not recovered: count=%d err=%v called=%v", count, err, executor.called)
	}
	current, _ := service.Store.Get(context.Background(), task.ID)
	if current.Status != Failed || current.Phase != "failed" {
		t.Fatalf("recovered task remained ambiguous: %+v", current)
	}
}
