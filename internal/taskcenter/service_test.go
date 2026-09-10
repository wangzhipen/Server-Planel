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
	task, err := service.Create(context.Background(), Task{UserID: "member", Source: SourceTransfer, SourceID: "transfer-1", HostID: "host-1", Name: "transfer"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Transition(context.Background(), "member", "member", task.ID, Failed, "source failed"); err != nil {
		t.Fatal(err)
	}
	cancelCalled, retryCalled := false, false
	service.CancelSource = func(_ context.Context, item Task) (Task, error) {
		cancelCalled = true
		return Task{ID: item.ID, UserID: item.UserID, Source: item.Source, SourceID: item.SourceID, HostID: item.HostID, Name: item.Name, Status: Cancelled}, nil
	}
	service.RetrySource = func(_ context.Context, item Task) (Task, error) {
		retryCalled = true
		return Task{ID: "transfer-2", UserID: item.UserID, Source: item.Source, SourceID: "transfer-2", HostID: item.HostID, Name: item.Name, RetryOf: item.ID, Attempt: item.Attempt + 1, Status: Queued}, nil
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
	if !retryCalled || retry.ID != "transfer-2" || retry.RetryOf != task.ID {
		t.Fatalf("retry adapter result = %#v called=%v", retry, retryCalled)
	}
}

func TestDockerTaskUsesDurableLifecycleAndSecretFreeSource(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store)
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
