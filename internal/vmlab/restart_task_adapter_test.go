package vmlab

import (
	"context"
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"testing"
	"time"
)

type restartAdapterStore struct {
	deleteContinuationTaskStore
	failAfterStop bool
}

func (s *restartAdapterStore) Transition(_ context.Context, _ string, status taskcenter.Status, message string, _ time.Time) (taskcenter.Task, error) {
	s.item.Status = status
	s.item.Message = message
	return s.item, nil
}
func (s *restartAdapterStore) SetStage(ctx context.Context, stage taskcenter.Stage) (taskcenter.Stage, error) {
	if s.failAfterStop && stage.Sequence == 2 && stage.Status == "success" {
		return taskcenter.Stage{}, errors.New("injected stage persistence failure")
	}
	return s.deleteContinuationTaskStore.SetStage(ctx, stage)
}
func restartAdapterFixture(t *testing.T, status taskcenter.Status) (*Service, Instance, *restartAdapterStore) {
	repo, ctx := testRepository(t)
	r := testCreateRequest()
	r.UserID = "owner"
	r.IPv4 = "10.77.0.93"
	id := "00000000-0000-4000-8000-000000000093"
	instance, _, err := repo.ReserveInstance(ctx, testInstance(id, r), r)
	if err != nil {
		t.Fatal(err)
	}
	instance.State = StateReady
	if err = repo.SetInstanceState(ctx, id, StateReady, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, err = repo.DB.ExecContext(ctx, `INSERT INTO tasks(id) VALUES('adapter-restart')`); err != nil {
		t.Fatal(err)
	}
	if _, _, err = repo.BeginPowerOperation(ctx, id, "adapter-restart", r.UserID, PowerRestart, "adapter-restart", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	store := &restartAdapterStore{deleteContinuationTaskStore: deleteContinuationTaskStore{powerReplayTaskStore: powerReplayTaskStore{item: taskcenter.Task{ID: "adapter-restart", UserID: r.UserID, Source: taskcenter.SourceVMLab, SourceID: "power:restart:" + id, Status: status}}}}
	return &Service{Repository: repo, Tasks: taskcenter.NewService(store)}, instance, store
}
func TestQueuedRestartCancellationSettlesOperationWithoutReleasingCompute(t *testing.T) {
	s, i, store := restartAdapterFixture(t, taskcenter.Queued)
	task, err := (TaskAdapter{s}).Cancel(context.Background(), store.item)
	if err != nil || task.Status != taskcenter.Cancelled {
		t.Fatalf("%+v %v", task, err)
	}
	if _, _, err = s.Repository.ActivePowerOperation(context.Background(), i.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("operation remained active %v", err)
	}
	c, _, err := s.Repository.GetCapacity(context.Background())
	if err != nil || c.CPUCommitted != i.VCPU || c.MemoryCommittedBytes != i.MemoryBytes {
		t.Fatalf("cancelled restart released compute %+v %v", c, err)
	}
}
func TestRunningRestartCannotBeCancelledOrRetriedAndRecoveryDoesNotExecute(t *testing.T) {
	s, i, store := restartAdapterFixture(t, taskcenter.Running)
	s.Executor = executorFunc(func(context.Context, ExecutorRequest) (ExecutorResponse, error) {
		t.Fatal("recovery must not issue side effects")
		return ExecutorResponse{}, nil
	})
	a := TaskAdapter{s}
	if _, err := a.Cancel(context.Background(), store.item); !errors.Is(err, taskcenter.ErrNotCancellable) {
		t.Fatal(err)
	}
	if _, err := a.Retry(context.Background(), hosts.User{ID: i.UserID}, store.item, taskcenter.Task{}); !errors.Is(err, taskcenter.ErrNotCancellable) {
		t.Fatal(err)
	}
	task, err := a.RecoverInterrupted(context.Background(), hosts.User{ID: i.UserID}, store.item)
	if err != nil || task.Status != taskcenter.Interrupted {
		t.Fatalf("%+v %v", task, err)
	}
	actual, err := s.Repository.GetInstance(context.Background(), i.ID)
	if err != nil || actual.State != StateOrphaned {
		t.Fatalf("%+v %v", actual, err)
	}
}
func TestRestartStageFailureAfterShutdownHasReconcileExit(t *testing.T) {
	s, i, store := restartAdapterFixture(t, taskcenter.Running)
	store.failAfterStop = true
	s.Executor = executorFunc(func(_ context.Context, r ExecutorRequest) (ExecutorResponse, error) {
		switch r.Operation {
		case ExecutorInspect:
			return ExecutorResponse{Success: true, State: "running"}, nil
		case ExecutorStop:
			return ExecutorResponse{Success: true, State: "stopped"}, nil
		default:
			t.Fatal("stage failure must not restart", r.Operation)
			return ExecutorResponse{}, nil
		}
	})
	if err := s.runPowerOperation(context.Background(), hosts.User{ID: i.UserID}, store.item, i, PowerRestart, "fixture"); err == nil {
		t.Fatal("stage persistence failed but task succeeded")
	}
	actual, err := s.Repository.GetInstance(context.Background(), i.ID)
	if err != nil || actual.State != StateOrphaned {
		t.Fatalf("no recovery exit %+v %v", actual, err)
	}
}
