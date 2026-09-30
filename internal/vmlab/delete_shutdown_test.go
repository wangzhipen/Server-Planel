package vmlab

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

func TestDeleteShutdownObservesLateStopWithoutRepeatingMutation(t *testing.T) {
	calls := 0
	s := &Service{Executor: deleteReconcileExecutor(func(ctx context.Context, request ExecutorRequest) (ExecutorResponse, error) {
		if request.Operation != ExecutorInspect || request.InstanceID != "vm-id" {
			t.Fatalf("unexpected mutation or target: %+v", request)
		}
		calls++
		if calls == 1 {
			return ExecutorResponse{}, ErrExecutorUnavailable
		}
		if calls == 2 {
			return ExecutorResponse{Success: true, State: "in shutdown"}, nil
		}
		return ExecutorResponse{Success: true, State: "shut off"}, nil
	})}
	result, err := s.waitForDeleteShutdown(context.Background(), "vm-id", time.Second, time.Millisecond)
	if err != nil || result.State != "stopped" || calls != 3 {
		t.Fatalf("result=%+v calls=%d err=%v", result, calls, err)
	}
}

type deleteContinuationTaskStore struct {
	powerReplayTaskStore
	stages []taskcenter.Stage
}

func (s *deleteContinuationTaskStore) SetStage(_ context.Context, stage taskcenter.Stage) (taskcenter.Stage, error) {
	s.stages = append(s.stages, stage)
	return stage, nil
}
func (s *deleteContinuationTaskStore) Stages(context.Context, string) ([]taskcenter.Stage, error) {
	return s.stages, nil
}
func (s *deleteContinuationTaskStore) UpdateFields(_ context.Context, _ string, status taskcenter.Status, progress int, message, errorMessage string, _ time.Time) (taskcenter.Task, error) {
	s.item.Status, s.item.Progress, s.item.Message, s.item.ErrorMessage = status, progress, message, errorMessage
	return s.item, nil
}

type deleteContinuationHostManager struct{ deleted string }

func (m *deleteContinuationHostManager) Create(context.Context, hosts.Host) (hosts.Host, error) {
	return hosts.Host{}, errors.New("unexpected Host creation")
}
func (m *deleteContinuationHostManager) DeleteIfPresent(_ context.Context, id string) error {
	m.deleted = id
	return nil
}

func TestDeleteOperationContinuesSameTaskAfterShutdownTimeout(t *testing.T) {
	repo, ctx, instance := createOrphanedDeleteFixture(t, DeletePurge)
	const taskID = "00000000-0000-4000-8000-000000000341"
	const hostID = "host-vm-delete-continuation"
	if _, err := repo.DB.ExecContext(ctx, `UPDATE vmlab_instances SET host_id=$1,state='deleting' WHERE id=$2`, hostID, instance.ID); err != nil {
		t.Fatal(err)
	}
	instance.HostID = hostID
	store := &deleteContinuationTaskStore{powerReplayTaskStore: powerReplayTaskStore{item: taskcenter.Task{ID: taskID, UserID: instance.UserID, Status: taskcenter.Running}}}
	manager := &deleteContinuationHostManager{}
	var operations []ExecutorOperation
	inspections := 0
	executor := deleteReconcileExecutor(func(_ context.Context, request ExecutorRequest) (ExecutorResponse, error) {
		operations = append(operations, request.Operation)
		switch request.Operation {
		case ExecutorInspect:
			inspections++
			if inspections == 1 {
				return ExecutorResponse{Success: true, State: "running"}, nil
			}
			return ExecutorResponse{Success: true, State: "stopped"}, nil
		case ExecutorStop:
			return ExecutorResponse{}, context.DeadlineExceeded
		case ExecutorPurgeInstance:
			if inspections != 2 || request.Network == nil {
				t.Fatal("purge before verified shutdown/network")
			}
			return ExecutorResponse{Success: true, State: "purged"}, nil
		default:
			t.Fatalf("unexpected request: %+v", request)
			return ExecutorResponse{}, ErrInvalidInput
		}
	})
	s := &Service{Repository: repo, Executor: executor, Tasks: taskcenter.NewService(store), HostManager: manager}
	if err := s.runDeleteOperation(ctx, hosts.User{ID: instance.UserID, Role: "admin"}, store.item, instance, DeletePurge); err != nil {
		t.Fatal(err)
	}
	if len(operations) != 4 || operations[0] != ExecutorInspect || operations[1] != ExecutorStop || operations[2] != ExecutorInspect || operations[3] != ExecutorPurgeInstance {
		t.Fatalf("operations=%v", operations)
	}
	actual, err := repo.GetInstance(ctx, instance.ID)
	if err != nil || actual.State != StateDeleted || manager.deleted != hostID {
		t.Fatalf("actual=%+v removedHost=%q err=%v", actual, manager.deleted, err)
	}
	capacity, _, err := repo.GetCapacity(ctx)
	if err != nil || capacity.CPUCommitted != 0 || capacity.MemoryCommittedBytes != 0 || capacity.DiskCommittedBytes != 0 {
		t.Fatalf("capacity=%+v err=%v", capacity, err)
	}
	foundWaiting := false
	for _, stage := range store.stages {
		if stage.TaskID != taskID {
			t.Fatal("continuation created a different task")
		}
		if stage.Name == "等待客户机正常关闭" {
			foundWaiting = true
		}
	}
	if !foundWaiting {
		t.Fatal("waiting state absent")
	}
}

func TestDeleteShutdownBoundedAndCancelled(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		if cancelled {
			cancel()
		}
		s := &Service{Executor: deleteReconcileExecutor(func(ctx context.Context, request ExecutorRequest) (ExecutorResponse, error) {
			if request.Operation != ExecutorInspect {
				t.Fatal("must never force shutdown")
			}
			return ExecutorResponse{Success: true, State: "running"}, nil
		})}
		_, err := s.waitForDeleteShutdown(ctx, "vm-id", 5*time.Millisecond, time.Millisecond)
		cancel()
		want := context.DeadlineExceeded
		if cancelled {
			want = context.Canceled
		}
		if !errors.Is(err, want) {
			t.Fatalf("cancelled=%v error=%v", cancelled, err)
		}
	}
}

func TestDeleteShutdownRejectsUnknownState(t *testing.T) {
	s := &Service{Executor: deleteReconcileExecutor(func(context.Context, ExecutorRequest) (ExecutorResponse, error) {
		return ExecutorResponse{Success: true, State: "paused"}, nil
	})}
	if _, err := s.waitForDeleteShutdown(context.Background(), "vm-id", time.Second, time.Millisecond); !errors.Is(err, ErrConflict) {
		t.Fatalf("unknown state should protect resources: %v", err)
	}
}
