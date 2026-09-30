package vmlab

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/google/uuid"
)

type powerReplayTaskStore struct{ item taskcenter.Task }

func (s powerReplayTaskStore) Create(_ context.Context, item taskcenter.Task) (taskcenter.Task, error) {
	return item, nil
}
func (s powerReplayTaskStore) Get(_ context.Context, id string) (taskcenter.Task, error) {
	if id != s.item.ID {
		return taskcenter.Task{}, taskcenter.ErrNotFound
	}
	return s.item, nil
}
func (s powerReplayTaskStore) List(context.Context, taskcenter.Filter) ([]taskcenter.Task, int, error) {
	return nil, 0, nil
}
func (s powerReplayTaskStore) Transition(context.Context, string, taskcenter.Status, string, time.Time) (taskcenter.Task, error) {
	return taskcenter.Task{}, errors.New("unexpected task transition")
}
func (s powerReplayTaskStore) AddLog(context.Context, string, string, string, time.Time) error {
	return nil
}
func (s powerReplayTaskStore) Logs(context.Context, string, int, int) ([]taskcenter.Log, error) {
	return nil, nil
}

// completedTaskRunStore lets service-admission tests assert that an operation
// was durably claimed without launching its asynchronous worker.
type completedTaskRunStore struct{ item taskcenter.Task }

func (s *completedTaskRunStore) Create(_ context.Context, item taskcenter.Task) (taskcenter.Task, error) {
	s.item = item
	return item, nil
}
func (s *completedTaskRunStore) Get(_ context.Context, id string) (taskcenter.Task, error) {
	if id != s.item.ID {
		return taskcenter.Task{}, taskcenter.ErrNotFound
	}
	item := s.item
	item.Status = taskcenter.Success
	return item, nil
}
func (s *completedTaskRunStore) List(context.Context, taskcenter.Filter) ([]taskcenter.Task, int, error) {
	return nil, 0, nil
}
func (s *completedTaskRunStore) Transition(context.Context, string, taskcenter.Status, string, time.Time) (taskcenter.Task, error) {
	return taskcenter.Task{}, errors.New("unexpected task transition")
}
func (s *completedTaskRunStore) AddLog(context.Context, string, string, string, time.Time) error {
	return nil
}
func (s *completedTaskRunStore) Logs(context.Context, string, int, int) ([]taskcenter.Log, error) {
	return nil, nil
}

type executorFunc func(context.Context, ExecutorRequest) (ExecutorResponse, error)

func (f executorFunc) Call(ctx context.Context, request ExecutorRequest) (ExecutorResponse, error) {
	return f(ctx, request)
}

func TestAdminCanClaimPowerOperationForAnotherOwnersInstance(t *testing.T) {
	repo, ctx := testRepository(t)
	request := testCreateRequest()
	request.UserID, request.IPv4 = "vm-owner", "10.77.0.61"
	const instanceID = "00000000-0000-4000-8000-000000000061"
	instance, _, err := repo.ReserveInstance(ctx, testInstance(instanceID, request), request)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SetInstanceState(ctx, instanceID, StateReady, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	store := &completedTaskRunStore{}
	service := &Service{Repository: repo, Tasks: taskcenter.NewService(store), Executor: executorFunc(func(context.Context, ExecutorRequest) (ExecutorResponse, error) {
		t.Fatal("completed task fixture must prevent the asynchronous worker from issuing executor calls")
		return ExecutorResponse{}, nil
	})}
	admin := hosts.User{ID: "temporary-admin", Role: "admin"}
	task, claimed, err := service.StartPowerOperation(ctx, admin, instanceID, PowerStop, "admin-stop-owner-vm-001")
	if err != nil {
		t.Fatalf("admin power operation was rejected after service authorization: %v", err)
	}
	if task.UserID != admin.ID || claimed.UserID != instance.UserID {
		t.Fatalf("task user=%q, instance owner=%q; want actor-owned task and owner-guarded resource claim", task.UserID, claimed.UserID)
	}
	activeTask, operation, err := repo.ActivePowerOperation(ctx, instanceID)
	if err != nil || activeTask != task.ID || operation != PowerStop {
		t.Fatalf("active task=%q operation=%q err=%v; expected durable stop claim", activeTask, operation, err)
	}
}

func TestNonAdminCannotClaimPowerOperationForAnotherOwnersInstance(t *testing.T) {
	repo, ctx := testRepository(t)
	request := testCreateRequest()
	request.UserID, request.IPv4 = "vm-owner", "10.77.0.62"
	const instanceID = "00000000-0000-4000-8000-000000000062"
	if _, _, err := repo.ReserveInstance(ctx, testInstance(instanceID, request), request); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetInstanceState(ctx, instanceID, StateReady, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	store := &completedTaskRunStore{}
	service := &Service{Repository: repo, Tasks: taskcenter.NewService(store), Executor: executorFunc(func(context.Context, ExecutorRequest) (ExecutorResponse, error) {
		t.Fatal("unauthorized user must be denied before the executor")
		return ExecutorResponse{}, nil
	})}
	if _, _, err := service.StartPowerOperation(ctx, hosts.User{ID: "other-user", Role: "member"}, instanceID, PowerStop, "member-stop-owner-vm-001"); !errors.Is(err, hosts.ErrDenied) {
		t.Fatalf("non-owner power operation error=%v, want access denied", err)
	}
	if _, _, err := repo.ActivePowerOperation(ctx, instanceID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unauthorized attempt claimed an operation: %v", err)
	}
}

func TestStartPowerOperationReplaysAfterStateChangesWithoutExecutor(t *testing.T) {
	repo, ctx := testRepository(t)
	request := testCreateRequest()
	request.UserID, request.IPv4 = "u1", "10.77.0.31"
	instanceID := "00000000-0000-4000-8000-000000000031"
	instance, _, err := repo.ReserveInstance(ctx, testInstance(instanceID, request), request)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SetInstanceState(ctx, instanceID, StateStopped, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.DB.ExecContext(ctx, `UPDATE vmlab_capacity SET cpu_committed=cpu_committed-$1,memory_committed_bytes=memory_committed_bytes-$2 WHERE id='local'`, instance.VCPU, instance.MemoryBytes); err != nil {
		t.Fatal(err)
	}

	const idempotencyKey = "repeat-start-1234"
	actorID := "u1"
	taskID := uuid.NewSHA1(uuid.NameSpaceURL, []byte("server-panel:vmlab:power-task:"+actorID+":"+string(PowerStart)+":"+idempotencyKey)).String()
	operationKey := actorID + ":" + string(PowerStart) + ":" + idempotencyKey
	if _, err := repo.DB.ExecContext(ctx, `INSERT INTO tasks(id) VALUES($1)`, taskID); err != nil {
		t.Fatal(err)
	}
	if _, replayed, err := repo.BeginPowerOperation(ctx, instanceID, taskID, actorID, PowerStart, operationKey, time.Now().UTC()); err != nil || replayed {
		t.Fatalf("initial operation claim replayed=%v err=%v", replayed, err)
	}
	if err := repo.FinishPowerOperation(ctx, instanceID, taskID, PowerReady, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}

	wantTask := taskcenter.Task{ID: taskID, UserID: actorID, Source: taskcenter.SourceVMLab, Status: taskcenter.Success, Name: "start VM"}
	tasks := taskcenter.NewService(powerReplayTaskStore{item: wantTask})
	service := &Service{Repository: repo, Tasks: tasks}
	gotTask, gotInstance, err := service.StartPowerOperation(ctx, hosts.User{ID: actorID, Role: "member"}, instanceID, PowerStart, idempotencyKey)
	if err != nil {
		t.Fatalf("completed request should replay even when no executor is available: %v", err)
	}
	if gotTask.ID != taskID || gotTask.Status != taskcenter.Success || gotInstance.State != StateReady {
		t.Fatalf("replay task=%+v instance=%+v; want original success task and ready instance", gotTask, gotInstance)
	}
}

func TestVMLabConsoleAuthorizationIsInstanceOwnedAndRequiresLiveState(t *testing.T) {
	repo, ctx := testRepository(t)
	request := testCreateRequest()
	request.UserID, request.IPv4 = "u1", "10.77.0.34"
	instanceID := "00000000-0000-4000-8000-000000000034"
	if _, _, err := repo.ReserveInstance(ctx, testInstance(instanceID, request), request); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetInstanceState(ctx, instanceID, StateReady, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	service := &Service{Repository: repo}
	owner := hosts.User{ID: "u1", Role: "member"}
	if instance, err := service.AuthorizeConsole(ctx, owner, instanceID); err != nil || instance.ID != instanceID {
		t.Fatalf("owner was denied console admission: instance=%+v err=%v", instance, err)
	}
	if _, err := service.AuthorizeConsole(ctx, hosts.User{ID: "u2", Role: "member"}, instanceID); !errors.Is(err, hosts.ErrDenied) {
		t.Fatalf("other user console admission error=%v, want access denied", err)
	}
	if _, err := service.AuthorizeConsole(ctx, owner, "not-a-uuid"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("invalid instance ID error=%v, want not found", err)
	}
	if err := repo.SetInstanceState(ctx, instanceID, StateStopped, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, err := service.AuthorizeConsole(ctx, owner, instanceID); !errors.Is(err, ErrConflict) {
		t.Fatalf("stopped VM console admission error=%v, want conflict", err)
	}
}

func TestReconcilePowerOperationUsesLibvirtStateWithoutRepeatingMutation(t *testing.T) {
	repo, ctx := testRepository(t)
	request := testCreateRequest()
	request.UserID, request.IPv4 = "u1", "10.77.0.32"
	instanceID := "00000000-0000-4000-8000-000000000032"
	instance, _, err := repo.ReserveInstance(ctx, testInstance(instanceID, request), request)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SetInstanceState(ctx, instanceID, StateReady, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	const taskID = "00000000-0000-4000-8000-000000000232"
	if _, err := repo.DB.ExecContext(ctx, `INSERT INTO tasks(id) VALUES($1)`, taskID); err != nil {
		t.Fatal(err)
	}
	if _, replayed, err := repo.BeginPowerOperation(ctx, instanceID, taskID, "u1", PowerStop, "u1:stop:reconcile-test-001", time.Now().UTC()); err != nil || replayed {
		t.Fatalf("stop claim replayed=%v err=%v", replayed, err)
	}
	if err := repo.SetInstanceState(ctx, instanceID, StateOrphaned, "panel restarted", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	var calls int
	service := &Service{Repository: repo, Executor: executorFunc(func(_ context.Context, request ExecutorRequest) (ExecutorResponse, error) {
		calls++
		if request.Operation != ExecutorInspect {
			t.Fatalf("reconciliation issued mutating operation %q", request.Operation)
		}
		return ExecutorResponse{Success: true, State: "shut off"}, nil
	})}
	got, err := service.ReconcilePowerOperation(ctx, hosts.User{ID: "u1", Role: "member"}, instanceID)
	if err != nil || got.State != StateStopped || calls != 1 {
		t.Fatalf("reconciled instance=%+v calls=%d err=%v", got, calls, err)
	}
	if _, _, err := repo.ActivePowerOperation(ctx, instanceID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("active power operation remains after verified reconciliation: %v", err)
	}
	capacity, _, err := repo.GetCapacity(ctx)
	if err != nil || capacity.CPUCommitted != 0 || capacity.MemoryCommittedBytes != 0 || capacity.DiskCommittedBytes != instance.DiskBytes {
		t.Fatalf("capacity=%+v err=%v; verified stop should release compute and retain disks", capacity, err)
	}
}

func TestReconcilePowerOperationKeepsOrphanedOnExecutorFailure(t *testing.T) {
	repo, ctx := testRepository(t)
	request := testCreateRequest()
	request.UserID, request.IPv4 = "u1", "10.77.0.33"
	instanceID := "00000000-0000-4000-8000-000000000033"
	if _, _, err := repo.ReserveInstance(ctx, testInstance(instanceID, request), request); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetInstanceState(ctx, instanceID, StateReady, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	const taskID = "00000000-0000-4000-8000-000000000233"
	if _, err := repo.DB.ExecContext(ctx, `INSERT INTO tasks(id) VALUES($1)`, taskID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := repo.BeginPowerOperation(ctx, instanceID, taskID, "u1", PowerStop, "u1:stop:reconcile-test-002", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetInstanceState(ctx, instanceID, StateOrphaned, "panel restarted", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	service := &Service{Repository: repo, Executor: executorFunc(func(context.Context, ExecutorRequest) (ExecutorResponse, error) {
		return ExecutorResponse{}, ErrExecutorUnavailable
	})}
	items, listErr := service.ListInstances(ctx, hosts.User{ID: "u1", Role: "member"})
	if listErr != nil || len(items) != 1 || !items[0].ReconcileAvailable {
		t.Fatalf("orphaned active power operation should advertise reconciliation: items=%+v err=%v", items, listErr)
	}
	if _, err := service.ReconcilePowerOperation(ctx, hosts.User{ID: "u1", Role: "member"}, instanceID); !errors.Is(err, ErrExecutorUnavailable) {
		t.Fatalf("reconcile error=%v; want executor unavailable", err)
	}
	instance, err := repo.GetInstance(ctx, instanceID)
	if err != nil || instance.State != StateOrphaned {
		t.Fatalf("instance=%+v err=%v; failed live inspection must preserve orphaned state", instance, err)
	}
	if _, _, err := repo.ActivePowerOperation(ctx, instanceID); err != nil {
		t.Fatalf("ambiguous operation must remain active after failed inspection: %v", err)
	}
}

func TestReconcileFailedCreateReleasesOnlyAfterExecutorProvesNoEffects(t *testing.T) {
	repo, ctx := testRepository(t)
	request := testCreateRequest()
	request.UserID, request.IPv4 = "u-create-reconcile", "10.77.0.45"
	instanceID := "00000000-0000-4000-8000-000000000045"
	instance, _, err := repo.ReserveInstance(ctx, testInstance(instanceID, request), request)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SetInstanceState(ctx, instanceID, StateOrphaned, "create result unknown", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	task := taskcenter.Task{ID: instance.TaskID, UserID: instance.UserID, Source: taskcenter.SourceVMLab, SourceID: "create:" + instance.ID, Status: taskcenter.Failed, Name: "create VM"}
	tasks := taskcenter.NewService(powerReplayTaskStore{item: task})
	var calls int
	service := &Service{Repository: repo, Tasks: tasks, Executor: executorFunc(func(_ context.Context, request ExecutorRequest) (ExecutorResponse, error) {
		calls++
		if request.Operation != ExecutorInspect {
			t.Fatalf("reconciliation attempted mutation %q", request.Operation)
		}
		return ExecutorResponse{Success: true, State: "absent", DataPresent: false}, nil
	})}
	listed, err := service.ListInstances(ctx, hosts.User{ID: instance.UserID, Role: "member"})
	if err != nil || len(listed) != 1 || !listed[0].ReconcileAvailable {
		t.Fatalf("failed create should advertise live reconciliation: instances=%+v err=%v", listed, err)
	}
	reconciled, err := service.ReconcilePowerOperation(ctx, hosts.User{ID: instance.UserID, Role: "member"}, instance.ID)
	if err != nil || calls != 1 || reconciled.State != StateFailed || reconciled.IPv4 != "" {
		t.Fatalf("reconciled instance=%+v calls=%d err=%v", reconciled, calls, err)
	}
	capacity, _, err := repo.GetCapacity(ctx)
	if err != nil || capacity.CPUCommitted != 0 || capacity.MemoryCommittedBytes != 0 || capacity.DiskCommittedBytes != 0 {
		t.Fatalf("capacity reservation leaked after proven no-op: %+v err=%v", capacity, err)
	}
}

func TestReconcileFailedCreatePreservesManagedDataAndReservation(t *testing.T) {
	repo, ctx := testRepository(t)
	request := testCreateRequest()
	request.UserID, request.IPv4 = "u-create-data", "10.77.0.46"
	instanceID := "00000000-0000-4000-8000-000000000046"
	instance, _, err := repo.ReserveInstance(ctx, testInstance(instanceID, request), request)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SetInstanceState(ctx, instanceID, StateOrphaned, "create result unknown", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	task := taskcenter.Task{ID: instance.TaskID, UserID: instance.UserID, Source: taskcenter.SourceVMLab, SourceID: "create:" + instance.ID, Status: taskcenter.Failed, Name: "create VM"}
	service := &Service{Repository: repo, Tasks: taskcenter.NewService(powerReplayTaskStore{item: task}), Executor: executorFunc(func(context.Context, ExecutorRequest) (ExecutorResponse, error) {
		return ExecutorResponse{Success: true, State: "absent", DataPresent: true}, nil
	})}
	updated, err := service.ReconcilePowerOperation(ctx, hosts.User{ID: instance.UserID, Role: "member"}, instance.ID)
	if err != nil || updated.State != StateFailed || updated.IPv4 != "" {
		t.Fatalf("managed data reconciliation=%+v err=%v; expected failed state and released IP", updated, err)
	}
	capacity, _, capacityErr := repo.GetCapacity(ctx)
	if capacityErr != nil || capacity.DiskCommittedBytes != instance.DiskBytes || capacity.CPUCommitted != 0 || capacity.MemoryCommittedBytes != 0 {
		t.Fatalf("managed data should retain disk commitment and release compute: capacity=%+v capacityErr=%v", capacity, capacityErr)
	}
}

func TestRestartReservationRetainedUntilVerifiedTerminalState(t *testing.T) {
	repo, ctx := testRepository(t)
	request := testCreateRequest()
	request.UserID = "owner"
	request.IPv4 = "10.77.0.91"
	id := "00000000-0000-4000-8000-000000000091"
	instance, _, err := repo.ReserveInstance(ctx, testInstance(id, request), request)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.SetInstanceState(ctx, id, StateReady, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	_, err = repo.DB.ExecContext(ctx, `INSERT INTO tasks(id) VALUES('restart-test')`)
	if err != nil {
		t.Fatal(err)
	}
	var beforeCPU, afterCPU uint32
	var beforeMem, afterMem uint64
	if err = repo.DB.QueryRowContext(ctx, `SELECT cpu_committed,memory_committed_bytes FROM vmlab_capacity WHERE id='local'`).Scan(&beforeCPU, &beforeMem); err != nil {
		t.Fatal(err)
	}
	if _, _, err = repo.BeginPowerOperation(ctx, id, "restart-test", "owner", PowerRestart, "restart-single-task", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, _, err = repo.BeginPowerOperation(ctx, id, "other-task", "owner", PowerRestart, "competing-restart", time.Now().UTC()); !errors.Is(err, ErrConflict) {
		t.Fatalf("concurrent operation claimed: %v", err)
	}
	if err = repo.FinishPowerOperation(ctx, id, "restart-test", PowerReady, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err = repo.DB.QueryRowContext(ctx, `SELECT cpu_committed,memory_committed_bytes FROM vmlab_capacity WHERE id='local'`).Scan(&afterCPU, &afterMem); err != nil {
		t.Fatal(err)
	}
	if beforeCPU != afterCPU || beforeMem != afterMem {
		t.Fatalf("restart changed commitment: %d/%d -> %d/%d", beforeCPU, beforeMem, afterCPU, afterMem)
	}
	got, err := repo.GetInstance(ctx, id)
	if err != nil || got.State != StateReady || got.HostID != instance.HostID || got.IPv4 != instance.IPv4 {
		t.Fatalf("restart changed association: %+v %v", got, err)
	}
}

func TestRestartWorkerUsesOneGracefulStopAndPreservesReservation(t *testing.T) {
	for _, cancelStop := range []bool{false, true} {
		t.Run(fmt.Sprint(cancelStop), func(t *testing.T) {
			repo, ctx := testRepository(t)
			request := testCreateRequest()
			request.UserID = "restart-owner"
			request.IPv4 = "10.77.0.92"
			id := "00000000-0000-4000-8000-000000000092"
			instance, _, err := repo.ReserveInstance(ctx, testInstance(id, request), request)
			if err != nil {
				t.Fatal(err)
			}
			if err = repo.SetInstanceState(ctx, id, StateReady, "", time.Now().UTC()); err != nil {
				t.Fatal(err)
			}
			instance.State = StateReady
			_, err = repo.DB.ExecContext(ctx, `INSERT INTO tasks(id) VALUES('restart-worker')`)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err = repo.BeginPowerOperation(ctx, id, "restart-worker", instance.UserID, PowerRestart, "worker-restart", time.Now().UTC()); err != nil {
				t.Fatal(err)
			}
			store := &deleteContinuationTaskStore{powerReplayTaskStore: powerReplayTaskStore{item: taskcenter.Task{ID: "restart-worker", UserID: instance.UserID, Status: taskcenter.Running}}}
			workerCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			stopCalls, startCalls, verified := 0, 0, 0
			service := &Service{Repository: repo, Tasks: taskcenter.NewService(store), GuestVerifier: guestVerifierFunc(func(context.Context, string, int, string, string) error { verified++; return nil }), Executor: executorFunc(func(_ context.Context, r ExecutorRequest) (ExecutorResponse, error) {
				if r.InstanceID != id {
					t.Fatal("cross-instance execution")
				}
				switch r.Operation {
				case ExecutorStop:
					stopCalls++
					if cancelStop {
						cancel()
						return ExecutorResponse{}, context.Canceled
					}
					return ExecutorResponse{Success: true, State: "stopped"}, nil
				case ExecutorStart:
					startCalls++
					return ExecutorResponse{Success: true, State: "running"}, nil
				case ExecutorInspect:
					return ExecutorResponse{Success: true, State: "running"}, nil
				default:
					t.Fatalf("unexpected operation %s", r.Operation)
					return ExecutorResponse{}, nil
				}
			})}
			err = service.runPowerOperation(workerCtx, hosts.User{ID: instance.UserID, Role: "member"}, store.item, instance, PowerRestart, "fixture-login-key")
			if (err != nil) != cancelStop {
				t.Fatalf("worker result %v cancelStop=%v", err, cancelStop)
			}
			if stopCalls != 1 || (cancelStop && (startCalls != 0 || verified != 0)) || (!cancelStop && (startCalls != 1 || verified != 1)) {
				t.Fatalf("stop=%d start=%d verified=%d", stopCalls, startCalls, verified)
			}
			capacity, _, err := repo.GetCapacity(ctx)
			if err != nil || capacity.CPUCommitted != instance.VCPU || capacity.MemoryCommittedBytes != instance.MemoryBytes {
				t.Fatalf("reservation changed: %+v %v", capacity, err)
			}
		})
	}
}
