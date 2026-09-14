package taskcenter

import (
	"context"
	"errors"
	"sort"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestReliabilityStateMachineRequiresCancellationBoundary(t *testing.T) {
	for _, item := range []struct {
		from, to Status
		ok       bool
	}{
		{Queued, Running, true},
		{Running, Cancelling, true},
		{Cancelling, Cancelled, true},
		{Running, Cancelled, false},
		{Interrupted, Running, false},
	} {
		if got := CanTransition(item.from, item.to); got != item.ok {
			t.Errorf("CanTransition(%q,%q)=%v, want %v", item.from, item.to, got, item.ok)
		}
	}
}

func TestRunCancelStopsCallbackAndPersistsTerminalState(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store)
	task, err := service.Create(context.Background(), Task{UserID: "u1", Source: SourceBackup, SourceID: EncodeBackupSource(BackupSource{Operation: "backup", SourceID: "source-1"}), Name: "backup"})
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	finished := make(chan error, 1)
	if err := service.Run(context.Background(), task, func(ctx context.Context) error {
		close(started)
		<-ctx.Done()
		finished <- ctx.Err()
		return ctx.Err()
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("task callback did not start")
	}
	if !service.CancelExecution(task.ID) {
		t.Fatal("CancelExecution did not find running task")
	}
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("callback error=%v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("task callback did not receive cancellation")
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		current, getErr := service.Get(context.Background(), "u1", "member", task.ID)
		if getErr == nil && current.Status == Cancelled {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	current, _ := service.Get(context.Background(), "u1", "member", task.ID)
	t.Fatalf("task did not reach cancelled: %#v", current)
}

func TestRunStopsWorkersWhenLifecycleEnds(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store)
	lifecycle, stop := context.WithCancel(context.Background())
	service.SetLifecycleContext(lifecycle)
	task, err := service.Create(context.Background(), Task{UserID: "u1", Source: SourceBackup, SourceID: EncodeBackupSource(BackupSource{Operation: "backup", SourceID: "source-1"}), Name: "backup"})
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	finished := make(chan error, 1)
	if err := service.Run(context.Background(), task, func(ctx context.Context) error {
		close(started)
		<-ctx.Done()
		finished <- ctx.Err()
		return ctx.Err()
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("task callback did not start")
	}
	stop()
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("callback error=%v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("lifecycle cancellation did not reach callback")
	}
}

type claimingMemoryStore struct{ *memoryStore }

func (s *claimingMemoryStore) Transition(_ context.Context, id string, status Status, message string, now time.Time) (Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	task, ok := s.tasks[id]
	if !ok {
		return Task{}, ErrNotFound
	}
	if status == Running && task.Status != Queued {
		return Task{}, ErrInvalidTransition
	}
	task.Status, task.Message, task.UpdatedAt = status, message, now
	s.tasks[id] = task
	return task, nil
}

func TestRunUsesDurableClaimForConcurrentWorkers(t *testing.T) {
	store := &claimingMemoryStore{memoryStore: newMemoryStore()}
	creator := NewService(store)
	task, err := creator.Create(context.Background(), Task{UserID: "u1", Source: SourceBackup, SourceID: EncodeBackupSource(BackupSource{Operation: "backup", SourceID: "source-1"}), Name: "backup"})
	if err != nil {
		t.Fatal(err)
	}
	first, second := NewService(store), NewService(store)
	var executions int32
	execute := func(context.Context) error {
		atomic.AddInt32(&executions, 1)
		return nil
	}
	if err := first.Run(context.Background(), task, execute); err != nil {
		t.Fatal(err)
	}
	if err := second.Run(context.Background(), task, execute); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		current, getErr := store.Get(context.Background(), task.ID)
		if getErr == nil && current.Status == Success {
			if got := atomic.LoadInt32(&executions); got != 1 {
				t.Fatalf("concurrent workers executed %d times, want 1", got)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	current, _ := store.Get(context.Background(), task.ID)
	t.Fatalf("task did not complete: %#v executions=%d", current, atomic.LoadInt32(&executions))
}

func TestRecoverInterruptedDelegatesToSourceAdapter(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store)
	task, err := service.Create(context.Background(), Task{UserID: "u1", Source: SourceBackup, SourceID: EncodeBackupSource(BackupSource{Operation: "backup", SourceID: "source-1"}), Name: "backup"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Transition(context.Background(), "u1", "member", task.ID, Running, "running"); err != nil {
		t.Fatal(err)
	}
	called := false
	service.RegisterSourceAdapter(SourceBackup, sourceAdapterFixture{recover: func(_ context.Context, item Task) (Task, error) {
		called = true
		return service.Transition(context.Background(), item.UserID, "admin", item.ID, Interrupted, "recovered as interrupted")
	}})
	items, err := service.RecoverInterrupted(context.Background())
	if err != nil || len(items) != 1 || !called || items[0].Status != Interrupted {
		t.Fatalf("recovery items=%#v called=%v err=%v", items, called, err)
	}
}

type pagedTaskStore struct{ *memoryStore }

func (s *pagedTaskStore) List(ctx context.Context, filter Filter) ([]Task, int, error) {
	items, total, err := s.memoryStore.List(ctx, filter)
	if err != nil {
		return nil, 0, err
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	start := filter.Offset
	if start > len(items) {
		start = len(items)
	}
	end := len(items)
	if filter.Limit > 0 && start+filter.Limit < end {
		end = start + filter.Limit
	}
	return items[start:end], total, nil
}

func TestRecoverInterruptedPagesBeyondStoreLimit(t *testing.T) {
	store := &pagedTaskStore{memoryStore: newMemoryStore()}
	service := NewService(store)
	for i := 0; i < 125; i++ {
		task, err := service.Create(context.Background(), Task{UserID: "u1", Source: SourceBackup, SourceID: EncodeBackupSource(BackupSource{Operation: "backup", SourceID: "source-1"}), Name: "backup"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = service.Transition(context.Background(), "u1", "admin", task.ID, Running, "running"); err != nil {
			t.Fatal(err)
		}
	}
	service.RegisterSourceAdapter(SourceBackup, sourceAdapterFixture{recover: func(_ context.Context, item Task) (Task, error) {
		return service.Transition(context.Background(), item.UserID, "admin", item.ID, Interrupted, "recovered as interrupted")
	}})
	items, err := service.RecoverInterrupted(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 125 {
		t.Fatalf("recovered %d tasks, want 125", len(items))
	}
}

type sourceAdapterFixture struct {
	recover func(context.Context, Task) (Task, error)
}

func (s sourceAdapterFixture) Cancel(_ context.Context, item Task) (Task, error) { return item, nil }
func (s sourceAdapterFixture) Retry(_ context.Context, _ hosts.User, item Task, _ Task) (Task, error) {
	return item, nil
}
func (s sourceAdapterFixture) RecoverInterrupted(ctx context.Context, _ hosts.User, item Task) (Task, error) {
	return s.recover(ctx, item)
}
