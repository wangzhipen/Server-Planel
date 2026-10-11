package taskcenter

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

type memoryStore struct {
	mu    sync.RWMutex
	tasks map[string]Task
	logs  map[string][]Log
}

func newMemoryStore() *memoryStore {
	return &memoryStore{tasks: map[string]Task{}, logs: map[string][]Log{}}
}
func (m *memoryStore) Create(_ context.Context, task Task) (Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tasks[task.ID] = task
	return task, nil
}
func (m *memoryStore) Get(_ context.Context, id string) (Task, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	task, ok := m.tasks[id]
	if !ok {
		return Task{}, ErrNotFound
	}
	return task, nil
}
func (m *memoryStore) List(_ context.Context, filter Filter) ([]Task, int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := []Task{}
	for _, task := range m.tasks {
		if filter.UserID != "" && task.UserID != filter.UserID {
			continue
		}
		if filter.Source != "" && task.Source != filter.Source {
			continue
		}
		if filter.Status != "" && task.Status != filter.Status {
			continue
		}
		result = append(result, task)
	}
	return result, len(result), nil
}
func (m *memoryStore) Transition(_ context.Context, id string, status Status, message string, now time.Time) (Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	task, ok := m.tasks[id]
	if !ok {
		return Task{}, ErrNotFound
	}
	task.Status, task.Message, task.UpdatedAt = status, message, now
	m.tasks[id] = task
	return task, nil
}
func (m *memoryStore) AddLog(_ context.Context, id, stream, message string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.tasks[id]; !ok {
		return ErrNotFound
	}
	m.logs[id] = append(m.logs[id], Log{Sequence: len(m.logs[id]) + 1, Stream: stream, Message: message, CreatedAt: now})
	return nil
}
func (m *memoryStore) Logs(_ context.Context, id string, after, limit int) ([]Log, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if _, ok := m.tasks[id]; !ok {
		return nil, ErrNotFound
	}
	result := []Log{}
	for _, log := range m.logs[id] {
		if log.Sequence > after && len(result) < limit {
			result = append(result, log)
		}
	}
	return result, nil
}

func TestTaskCenterPersistsLifecycleAndRedactsLogs(t *testing.T) {
	now := time.Date(2026, 8, 21, 0, 0, 0, 0, time.UTC)
	service := NewService(newMemoryStore())
	service.Now = func() time.Time { return now }
	service.AccessibleHostIDs = func(context.Context, string, string) ([]string, error) { return []string{"host-1"}, nil }
	events := make([]LifecycleEvent, 0, 3)
	service.OnEvent = func(_ context.Context, event LifecycleEvent) { events = append(events, event) }
	task, err := service.Create(context.Background(), Task{UserID: "user-1", Source: SourceOperations, SourceID: "op-1", HostID: "host-1", Name: "系统巡检"})
	if err != nil || task.Status != Queued || task.ID == "" {
		t.Fatalf("create = %#v, %v", task, err)
	}
	if _, err := service.Transition(context.Background(), "user-1", "member", task.ID, Running, "开始执行"); err != nil {
		t.Fatal(err)
	}
	if err := service.AddLog(context.Background(), "user-1", "member", task.ID, "stdout", "password=do-not-store"); err != nil {
		t.Fatal(err)
	}
	logs, err := service.Logs(context.Background(), "user-1", "member", task.ID, 0, 10)
	if err != nil || len(logs) != 1 || logs[0].Message != "[REDACTED]" {
		t.Fatalf("logs = %#v, %v", logs, err)
	}
	if _, err := service.Transition(context.Background(), "user-1", "member", task.ID, Failed, "连接失败"); err != nil {
		t.Fatal(err)
	}
	retry, err := service.Retry(context.Background(), "user-1", "member", task.ID)
	if err != nil || retry.Status != Queued || retry.RetryOf != task.ID || retry.Attempt != 2 {
		t.Fatalf("retry = %#v, %v", retry, err)
	}
	if _, err := service.Cancel(context.Background(), "user-1", "member", retry.ID); err != nil {
		t.Fatal(err)
	}
	if len(events) < 4 || !events[0].Created || events[1].Status != Running || events[2].Status != Failed {
		t.Fatalf("lifecycle events=%#v", events)
	}
	if _, err := service.Transition(context.Background(), "other", "member", task.ID, Running, "越权"); !errors.Is(err, ErrDenied) {
		t.Fatalf("cross-user transition = %v", err)
	}
}

func TestTaskCenterRedactsAPIKeyVariants(t *testing.T) {
	service := NewService(newMemoryStore())
	task, err := service.Create(context.Background(), Task{UserID: "user-1", Source: SourceOperations, SourceID: "op-api-key", HostID: "host-1", Name: "key safety"})
	if err != nil {
		t.Fatal(err)
	}
	for _, message := range []string{"API_KEY=hidden", "api key: hidden", "api-key=hidden", "apikey=hidden"} {
		if err := service.AddLog(context.Background(), "user-1", "member", task.ID, "stdout", message); err != nil {
			t.Fatal(err)
		}
	}
	logs, err := service.Logs(context.Background(), "user-1", "member", task.ID, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range logs {
		if item.Message != "[REDACTED]" {
			t.Fatalf("API key variant was persisted: %#v", item)
		}
	}
}

func TestTaskCenterRejectsInvalidTransitionsAndFiltersByOwner(t *testing.T) {
	service := NewService(newMemoryStore())
	task, err := service.Create(context.Background(), Task{UserID: "admin", Source: SourceTransfer, Name: "传输"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Transition(context.Background(), "admin", "admin", task.ID, Success, "跳过执行"); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("invalid transition = %v", err)
	}
	if _, err := service.Get(context.Background(), "member", "member", task.ID); !errors.Is(err, ErrDenied) {
		t.Fatalf("member get = %v", err)
	}
	items, total, err := service.List(context.Background(), "member", "member", Filter{})
	if err != nil || total != 0 || len(items) != 0 {
		t.Fatalf("member list = %#v, %d, %v", items, total, err)
	}
}

func TestSourceAdaptersDriveCancelAndRetry(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store)
	service.AccessibleHostIDs = func(context.Context, string, string) ([]string, error) { return []string{"host-1"}, nil }
	task, err := service.Create(context.Background(), Task{UserID: "member", Source: SourceTransfer, SourceID: "transfer-1", HostID: "host-1", Name: "transfer"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Transition(context.Background(), "member", "member", task.ID, Failed, "source failed"); err != nil {
		t.Fatal(err)
	}
	cancelCalled, retryCalled, reservedID := false, false, ""
	service.CancelSource = func(_ context.Context, item Task) (Task, error) {
		cancelCalled = true
		return Task{ID: item.ID, UserID: item.UserID, Source: item.Source, SourceID: item.SourceID, HostID: item.HostID, Name: item.Name, Status: Cancelled}, nil
	}
	service.RetrySource = func(_ context.Context, item Task, reserved Task) (Task, error) {
		retryCalled = true
		reservedID = reserved.ID
		return Task{ID: reserved.ID, UserID: item.UserID, Source: item.Source, SourceID: "transfer-2", HostID: item.HostID, Name: item.Name, RetryOf: item.ID, Attempt: item.Attempt + 1, Status: Queued}, nil
	}
	if _, err := service.Cancel(context.Background(), "member", "member", task.ID); err != nil {
		t.Fatal(err)
	}
	if !cancelCalled {
		t.Fatal("cancel adapter was not called")
	}
	retry, err := service.Retry(context.Background(), "member", "member", task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !retryCalled || retry.ID != reservedID || retry.RetryOf != task.ID {
		t.Fatalf("retry adapter result = %#v called=%v", retry, retryCalled)
	}
}

func TestSoftwareRetryReservationBindsNewSourceBeforeExecution(t *testing.T) {
	ctx := context.Background()
	store := newMemoryStore()
	service := NewService(store)
	parent, err := service.Create(ctx, Task{UserID: "owner", Source: SourceSoftware, SourceID: "original-software-task", HostID: "host-1", Name: "install compose"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Transition(ctx, "owner", "admin", parent.ID, Failed, "download failed"); err != nil {
		t.Fatal(err)
	}
	calls := 0
	service.RetrySource = func(ctx context.Context, previous, reserved Task) (Task, error) {
		calls++
		if previous.SourceID != "original-software-task" || reserved.SourceID != reserved.ID || reserved.SourceID == previous.SourceID {
			t.Fatalf("incorrect source binding: parent=%+v child=%+v", previous, reserved)
		}
		// Source creation mirrors this already durable child, as the real
		// software adapter does. Cancellation must address the new source.
		return service.Get(ctx, "owner", "admin", reserved.ID)
	}
	child, err := service.Retry(ctx, "owner", "admin", parent.ID)
	if err != nil || child.SourceID != child.ID {
		t.Fatalf("retry=%+v err=%v", child, err)
	}
	service.CancelSource = func(_ context.Context, item Task) (Task, error) {
		if item.SourceID != child.ID {
			t.Fatalf("cancel addressed old source: %+v", item)
		}
		return item, nil
	}
	if _, err = service.Cancel(ctx, "owner", "admin", child.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Retry(ctx, "owner", "admin", parent.ID); err != nil || calls != 1 {
		t.Fatalf("duplicate retry: calls=%d err=%v", calls, err)
	}
	unchanged, err := store.Get(ctx, parent.ID)
	if err != nil || unchanged.Status != Failed || unchanged.SourceID != "original-software-task" {
		t.Fatalf("parent changed: %+v err=%v", unchanged, err)
	}
}

func TestRetrySourceFailureMarksReservationFailed(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store)
	service.AccessibleHostIDs = func(context.Context, string, string) ([]string, error) { return []string{"host-1"}, nil }
	parent, err := service.Create(context.Background(), Task{UserID: "member", Source: SourceTransfer, Name: "retry failure"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Transition(context.Background(), "member", "member", parent.ID, Failed, "source failed"); err != nil {
		t.Fatal(err)
	}
	service.RetrySource = func(context.Context, Task, Task) (Task, error) {
		return Task{}, errors.New("provider unavailable")
	}
	if _, err := service.Retry(context.Background(), "member", "member", parent.ID); err == nil {
		t.Fatal("retry unexpectedly succeeded")
	}
	failed, err := store.Get(context.Background(), parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	child, _, err := store.List(context.Background(), Filter{UserID: "member", Limit: 10})
	if err != nil || len(child) != 2 {
		t.Fatalf("retry rows = %#v err=%v", child, err)
	}
	var reservation Task
	for _, item := range child {
		if item.RetryOf == parent.ID {
			reservation = item
		}
	}
	if reservation.Status != Failed || failed.Status != Failed {
		t.Fatalf("parent=%+v reservation=%+v", failed, reservation)
	}
	second, err := service.Retry(context.Background(), "member", "member", parent.ID)
	if err != nil || second.ID != reservation.ID || second.Status != Failed {
		t.Fatalf("second retry = %+v err=%v", second, err)
	}
}

func TestRetryRechecksHostAuthorization(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store)
	service.AccessibleHostIDs = func(context.Context, string, string) ([]string, error) { return []string{"host-a"}, nil }
	parent, err := service.Create(context.Background(), Task{UserID: "member", Source: SourceOperations, HostID: "host-b", Name: "revoked host"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Transition(context.Background(), "member", "member", parent.ID, Failed, "source failed"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Retry(context.Background(), "member", "member", parent.ID); !errors.Is(err, ErrDenied) {
		t.Fatalf("retry after host revoke = %v", err)
	}
	items, _, err := store.List(context.Background(), Filter{UserID: "member", Limit: 10})
	if err != nil || len(items) != 1 {
		t.Fatalf("retry created child after denial: items=%+v err=%v", items, err)
	}
}

func TestRetryCancellationStillPersistsFailedReservation(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store)
	parent, err := service.Create(context.Background(), Task{UserID: "member", Source: SourceTransfer, Name: "cancelled retry"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Transition(context.Background(), "member", "member", parent.ID, Failed, "source failed"); err != nil {
		t.Fatal(err)
	}
	service.RetrySource = func(context.Context, Task, Task) (Task, error) { return Task{}, context.Canceled }
	if _, err := service.Retry(context.Background(), "member", "member", parent.ID); !errors.Is(err, context.Canceled) {
		t.Fatalf("retry cancellation error = %v", err)
	}
	items, _, err := store.List(context.Background(), Filter{UserID: "member", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.RetryOf == parent.ID && item.Status != Failed {
			t.Fatalf("cancelled retry reservation remained nonterminal: %+v", item)
		}
	}
}

func TestSyncMirrorProjectsLifecycleWithoutRegressingTerminalState(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store)
	queued := Task{ID: "deployment-1", UserID: "admin", Source: SourceDeployment, Name: "deployment", Status: Queued}
	if _, err := service.SyncMirror(context.Background(), queued); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SyncMirror(context.Background(), Task{ID: "deployment-fast", UserID: "admin", Source: SourceDeployment, Name: "fast deployment", Status: Success, Progress: 100}); err != nil {
		t.Fatal(err)
	}
	fast, err := store.Get(context.Background(), "deployment-fast")
	if err != nil || fast.Status != Success {
		t.Fatalf("offline completed mirror = %+v err=%v", fast, err)
	}
	if _, err := service.SyncMirror(context.Background(), Task{ID: queued.ID, UserID: queued.UserID, Source: queued.Source, Name: queued.Name, Status: Running, Progress: 40}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SyncMirror(context.Background(), Task{ID: queued.ID, UserID: queued.UserID, Source: queued.Source, Name: queued.Name, Status: Success, Progress: 100}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SyncMirror(context.Background(), Task{ID: queued.ID, UserID: queued.UserID, Source: queued.Source, Name: queued.Name, Status: Running, Progress: 60}); err != nil {
		t.Fatal(err)
	}
	current, err := store.Get(context.Background(), queued.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Status != Success {
		t.Fatalf("terminal mirror regressed: %+v", current)
	}
}

func TestDockerTaskUsesDurableLifecycleAndSecretFreeSource(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store)
	service.AccessibleHostIDs = func(context.Context, string, string) ([]string, error) { return []string{"host-1"}, nil }
	task, err := service.Create(context.Background(), Task{UserID: "member", Source: SourceDocker, SourceID: EncodeDockerSourceWithMode("host-1", "ssh", protocol.DockerRequest{Action: "stop", ContainerID: "web-1"}), HostID: "host-1", Name: "Docker stop"})
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != Queued {
		t.Fatalf("Docker task status = %s", task.Status)
	}
	source, decodeErr := DecodeDockerSource(task.SourceID)
	if decodeErr != nil || source.AccessMode != "ssh" {
		t.Fatalf("Docker task access mode = %#v err=%v", source, decodeErr)
	}
	if _, err = service.Transition(context.Background(), "member", "member", task.ID, Running, "Docker 操作执行中"); err != nil {
		t.Fatal(err)
	}
	if err = service.AddLog(context.Background(), "member", "member", task.ID, "info", "container=web-1"); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Transition(context.Background(), "member", "member", task.ID, Failed, "Docker 操作失败"); err != nil {
		t.Fatal(err)
	}
	retry, err := service.Retry(context.Background(), "member", "member", task.ID)
	if err != nil || retry.Source != SourceDocker || retry.Status != Queued || retry.RetryOf != task.ID || retry.Attempt != 2 {
		t.Fatalf("Docker retry = %#v, %v", retry, err)
	}
}

func TestDockerTaskCancellationDoesNotMarkRunningOperationCancelled(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store)
	task, err := service.Create(context.Background(), Task{UserID: "member", Source: SourceDocker, SourceID: "docker-source", HostID: "host-1", Name: "Docker operation"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Transition(context.Background(), "member", "member", task.ID, Running, "running"); err != nil {
		t.Fatal(err)
	}
	service.CancelSource = func(context.Context, Task) (Task, error) { return Task{}, ErrNotCancellable }
	if _, err = service.Cancel(context.Background(), "member", "member", task.ID); !errors.Is(err, ErrNotCancellable) {
		t.Fatalf("Docker cancel error = %v", err)
	}
	current, err := service.Get(context.Background(), "member", "member", task.ID)
	if err != nil || current.Status != Running {
		t.Fatalf("Docker task after rejected cancel = %#v err=%v", current, err)
	}
}
