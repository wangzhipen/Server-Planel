package deployment

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	core "github.com/dapenginfo/server-panel-v4/internal/deployment"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	pluginregistry "github.com/dapenginfo/server-panel-v4/internal/plugin"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

type hostReader struct{}

func (hostReader) AuthorizeHost(_ hosts.User, id string) (hosts.Host, error) {
	if id != "host-a" {
		return hosts.Host{}, hosts.ErrDenied
	}
	return hosts.Host{ID: "host-a", OS: "Ubuntu 24.04", ConnectionMode: "agent", Enabled: true}, nil
}

type pluginReader struct{}

func (pluginReader) Get(context.Context, string) (pluginregistry.Plugin, error) {
	return pluginregistry.Plugin{ID: core.PluginID, Enabled: true}, nil
}

// executor installs at once, or waits until the deployment is cancelled.
type executor struct {
	block   bool
	started chan struct{}
}

func (e *executor) Install(ctx context.Context, _ hosts.User, _ hosts.Host, _ core.Manifest, _ string, log func(string, string) error) error {
	_ = log("stdout", "installing")
	if !e.block {
		return nil
	}
	close(e.started)
	<-ctx.Done()
	return ctx.Err()
}

func (e *executor) Health(context.Context, hosts.User, hosts.Host, core.Manifest, string, func(string, string) error) error {
	return nil
}

func (e *executor) Rollback(context.Context, hosts.User, hosts.Host, core.Manifest, string, func(string, string) error) error {
	return nil
}

var admin = hosts.User{ID: "admin", Role: "admin"}

func newRuntime(exec core.Executor) *core.Service {
	return core.NewService(hostReader{}, pluginReader{}, core.NewMemoryStore(), core.StaticEnvironmentDetector{OS: "ubuntu", OSVersion: "24.04", PackageManager: "apt"}, exec, nil)
}

// memoryTasks keeps the task center's rows in memory, as the panel's
// PostgreSQL store would.
type memoryTasks struct {
	mu    sync.Mutex
	tasks map[string]taskcenter.Task
	logs  map[string][]taskcenter.Log
}

func (m *memoryTasks) Create(_ context.Context, task taskcenter.Task) (taskcenter.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tasks[task.ID] = task
	return task, nil
}

func (m *memoryTasks) Get(_ context.Context, id string) (taskcenter.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	task, ok := m.tasks[id]
	if !ok {
		return taskcenter.Task{}, taskcenter.ErrNotFound
	}
	return task, nil
}

func (m *memoryTasks) List(_ context.Context, filter taskcenter.Filter) ([]taskcenter.Task, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := []taskcenter.Task{}
	for _, task := range m.tasks {
		if filter.UserID == "" || task.UserID == filter.UserID {
			result = append(result, task)
		}
	}
	return result, len(result), nil
}

func (m *memoryTasks) Transition(_ context.Context, id string, status taskcenter.Status, message string, now time.Time) (taskcenter.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	task, ok := m.tasks[id]
	if !ok {
		return taskcenter.Task{}, taskcenter.ErrNotFound
	}
	task.Status, task.Message, task.UpdatedAt = status, message, now
	m.tasks[id] = task
	return task, nil
}

func (m *memoryTasks) AddLog(_ context.Context, id, stream, message string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.logs[id] = append(m.logs[id], taskcenter.Log{Sequence: len(m.logs[id]) + 1, Stream: stream, Message: message, CreatedAt: now})
	return nil
}

func (m *memoryTasks) Logs(_ context.Context, id string, after, limit int) ([]taskcenter.Log, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := []taskcenter.Log{}
	for _, log := range m.logs[id] {
		if log.Sequence > after && len(result) < limit {
			result = append(result, log)
		}
	}
	return result, nil
}

func newTaskCenter(*testing.T) *taskcenter.Service {
	tasks := taskcenter.NewService(&memoryTasks{tasks: map[string]taskcenter.Task{}, logs: map[string][]taskcenter.Log{}})
	tasks.AccessibleHostIDs = func(context.Context, string, string) ([]string, error) { return []string{"host-a"}, nil }
	return tasks
}

func waitStatus(t *testing.T, service *Service, id string, want ...core.Status) core.Task {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	var last core.Task
	for time.Now().Before(deadline) {
		item, err := service.Get(context.Background(), admin, id)
		if err == nil {
			last = item
			for _, status := range want {
				if item.Status == status {
					return item
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("deployment %s is %s (%s), want one of %v", id, last.Status, last.Error, want)
	return core.Task{}
}

func TestServiceRunsADeploymentThroughTheRuntime(t *testing.T) {
	service := NewService(newRuntime(&executor{}))
	ctx := context.Background()
	if len(service.Catalog()) == 0 {
		t.Fatal("the catalog is empty")
	}
	manifest, _, prerequisites, _, _, err := service.Plan(ctx, admin, "nginx-agent", "host-a")
	if err != nil || manifest.ID != "nginx-agent" {
		t.Fatalf("Plan = %q, %v", manifest.ID, err)
	}
	_ = prerequisites
	if _, _, _, _, _, err := service.Plan(ctx, admin, "nginx-agent", "host-b"); err == nil {
		t.Fatal("Plan on a host the user may not use was accepted")
	}
	if _, err := service.Create(ctx, admin, "nginx-agent", "host-a", false); err == nil {
		t.Fatal("a deployment was created without confirming it")
	}
	task, err := service.Create(ctx, admin, "nginx-agent", "host-a", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Start(ctx, admin, task.ID); err != nil {
		t.Fatal(err)
	}
	done := waitStatus(t, service, task.ID, core.Completed, core.Failed)
	if done.Status != core.Completed {
		t.Fatalf("deployment ended %s: %s", done.Status, done.Error)
	}
	listed, err := service.List(ctx, admin)
	if err != nil || len(listed) != 1 || listed[0].ID != task.ID {
		t.Fatalf("List = %d tasks, %v", len(listed), err)
	}
	logs, err := service.Logs(ctx, admin, task.ID)
	if err != nil || len(logs) == 0 {
		t.Fatalf("Logs = %d lines, %v", len(logs), err)
	}
	if _, err := service.Get(ctx, hosts.User{ID: "someone", Role: "member"}, task.ID); err == nil {
		t.Fatal("another member could read the deployment")
	}
}

func TestServiceCancelsThroughTheTaskCenter(t *testing.T) {
	ctx := context.Background()
	exec := &executor{block: true, started: make(chan struct{})}
	runtime := newRuntime(exec)
	tasks := newTaskCenter(t)
	service := NewService(runtime, tasks)
	tasks.RegisterSourceAdapter(taskcenter.SourceDeployment, TaskCenterAdapter{Runtime: service})
	if runtime.Tasks != tasks {
		t.Fatal("NewService did not hand the task center to the runtime")
	}
	task, err := service.Create(ctx, admin, "nginx-agent", "host-a", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Start(ctx, admin, task.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-exec.started:
	case <-time.After(10 * time.Second):
		t.Fatal("the deployment did not start installing")
	}
	// The task center shows the deployment while it runs.
	mirrored, err := tasks.Get(ctx, admin.ID, admin.Role, task.ID)
	if err != nil || mirrored.Source != taskcenter.SourceDeployment {
		t.Fatalf("the task center does not show the deployment: %+v, %v", mirrored, err)
	}
	if _, err := service.Cancel(ctx, admin, task.ID); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if got := waitStatus(t, service, task.ID, core.Cancelled, core.Failed); got.Status != core.Cancelled {
		t.Fatalf("after Cancel the deployment is %s (%s)", got.Status, got.Error)
	}
}

func TestServiceCancelFallsBackToTheRuntime(t *testing.T) {
	// A deployment the task center does not know is cancelled at the source.
	ctx := context.Background()
	exec := &executor{block: true, started: make(chan struct{})}
	runtime := newRuntime(exec)
	service := NewService(runtime)
	task, err := service.Create(ctx, admin, "nginx-agent", "host-a", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Start(ctx, admin, task.ID); err != nil {
		t.Fatal(err)
	}
	<-exec.started
	// A task center that came later and has no row for it.
	tasks := newTaskCenter(t)
	service.tasks = tasks
	if _, err := service.Cancel(ctx, admin, "missing-in-task-center"); err == nil {
		t.Fatal("cancelling an unknown deployment succeeded")
	}
	if _, err := service.Cancel(ctx, admin, task.ID); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	waitStatus(t, service, task.ID, core.Cancelled, core.Failed)
}

func TestNilSafety(t *testing.T) {
	var nothing *Service
	nothing.SetTaskCenter(nil)
	NewService(nil, nil).SetTaskCenter(nil)
	adapter := TaskCenterAdapter{}
	if _, err := adapter.Cancel(context.Background(), taskcenter.Task{ID: "x"}); !errors.Is(err, taskcenter.ErrInvalidTask) {
		t.Fatalf("Cancel without a runtime = %v", err)
	}
	if _, err := adapter.Retry(context.Background(), admin, taskcenter.Task{ID: "x"}, taskcenter.Task{ID: "y"}); !errors.Is(err, taskcenter.ErrInvalidTask) {
		t.Fatalf("Retry without a runtime = %v", err)
	}
	item := taskcenter.Task{ID: "x", Status: taskcenter.Running}
	if got, err := adapter.RecoverInterrupted(context.Background(), admin, item); err != nil || got.ID != "x" || got.Status != taskcenter.Running {
		t.Fatalf("RecoverInterrupted without a runtime = %+v, %v", got, err)
	}
}

func TestToTaskCenterStatus(t *testing.T) {
	cases := map[core.Status]taskcenter.Status{
		core.Checking: taskcenter.Running, core.Installing: taskcenter.Running, core.Deploying: taskcenter.Running,
		core.HealthCheck: taskcenter.Running, core.Rollback: taskcenter.Running,
		core.Completed: taskcenter.Success, core.Failed: taskcenter.Failed, core.Cancelled: taskcenter.Cancelled,
		"": taskcenter.Queued,
	}
	for from, want := range cases {
		got := toTaskCenter(core.Task{ID: "d1", UserID: "u", HostID: "h", DeploymentName: "nginx", Status: from, Progress: 40, Error: "e"})
		if got.Status != want {
			t.Errorf("%q maps to %q, want %q", from, got.Status, want)
		}
		if got.Source != taskcenter.SourceDeployment || got.SourceID != "d1" || got.Name != "nginx" || got.Progress != 40 || got.Message != "e" {
			t.Errorf("%q: fields not carried over: %+v", from, got)
		}
	}
}
