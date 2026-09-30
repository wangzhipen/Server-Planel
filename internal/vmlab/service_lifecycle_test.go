package vmlab

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

type deleteReconcileExecutor func(context.Context, ExecutorRequest) (ExecutorResponse, error)

func (f deleteReconcileExecutor) Call(ctx context.Context, request ExecutorRequest) (ExecutorResponse, error) {
	return f(ctx, request)
}

func TestAdminCanClaimDeleteOperationForAnotherOwnersInstance(t *testing.T) {
	repo, ctx := testRepository(t)
	request := testCreateRequest()
	request.UserID, request.IPv4 = "vm-owner", "10.77.0.63"
	const instanceID = "00000000-0000-4000-8000-000000000063"
	instance, _, err := repo.ReserveInstance(ctx, testInstance(instanceID, request), request)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SetInstanceState(ctx, instanceID, StateReady, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	store := &completedTaskRunStore{}
	service := &Service{Repository: repo, Tasks: taskcenter.NewService(store), Executor: deleteReconcileExecutor(func(context.Context, ExecutorRequest) (ExecutorResponse, error) {
		t.Fatal("completed task fixture must prevent the asynchronous worker from issuing executor calls")
		return ExecutorResponse{}, nil
	})}
	admin := hosts.User{ID: "temporary-admin", Role: "admin"}
	task, claimed, err := service.StartDeleteOperation(ctx, admin, instanceID, DeleteRequest{Mode: DeletePurge, Confirm: true, IdempotencyKey: "admin-purge-owner-vm-001"})
	if err != nil {
		t.Fatalf("admin deletion was rejected after service authorization: %v", err)
	}
	if task.UserID != admin.ID || claimed.UserID != instance.UserID || claimed.State != StateDeleting {
		t.Fatalf("task=%+v claimed=%+v; want actor-owned task and deleting resource owned by %q", task, claimed, instance.UserID)
	}
	activeTask, mode, err := repo.ActiveDeleteOperation(ctx, instanceID)
	if err != nil || activeTask != task.ID || mode != DeletePurge {
		t.Fatalf("active task=%q mode=%q err=%v; expected durable purge claim", activeTask, mode, err)
	}
}

func TestOrphanedCreateDeletionRequiresMatchingTerminalTask(t *testing.T) {
	instance := Instance{ID: "00000000-0000-4000-8000-000000000241", UserID: "owner", TaskID: "create-task", State: StateOrphaned}
	actor := hosts.User{ID: "owner", Role: "member"}
	cases := []struct {
		name   string
		task   taskcenter.Task
		hostID string
		want   error
	}{
		{name: "matching failed create", task: taskcenter.Task{ID: "create-task", UserID: "owner", Source: taskcenter.SourceVMLab, SourceID: "create:" + instance.ID, Status: taskcenter.Failed}},
		{name: "create still running", task: taskcenter.Task{ID: "create-task", UserID: "owner", Source: taskcenter.SourceVMLab, SourceID: "create:" + instance.ID, Status: taskcenter.Running}, want: ErrConflict},
		{name: "wrong source id", task: taskcenter.Task{ID: "create-task", UserID: "owner", Source: taskcenter.SourceVMLab, SourceID: "create:another-instance", Status: taskcenter.Failed}, want: ErrConflict},
		{name: "wrong source", task: taskcenter.Task{ID: "create-task", UserID: "owner", Source: taskcenter.SourceTransfer, SourceID: "create:" + instance.ID, Status: taskcenter.Failed}, want: ErrConflict},
		{name: "wrong task owner", task: taskcenter.Task{ID: "create-task", UserID: "another-owner", Source: taskcenter.SourceVMLab, SourceID: "create:" + instance.ID, Status: taskcenter.Failed}, want: ErrConflict},
		{name: "host-linked orphan", task: taskcenter.Task{ID: "create-task", UserID: "owner", Source: taskcenter.SourceVMLab, SourceID: "create:" + instance.ID, Status: taskcenter.Failed}, hostID: "host-vm-test", want: ErrConflict},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			candidate := instance
			candidate.HostID = test.hostID
			service := &Service{Tasks: taskcenter.NewService(powerReplayTaskStore{item: test.task})}
			err := service.validateOrphanedCreateForDelete(context.Background(), actor, candidate)
			if test.want == nil && err != nil {
				t.Fatalf("terminal failed create was rejected: %v", err)
			}
			if test.want != nil && !errors.Is(err, test.want) {
				t.Fatalf("deletion precondition error=%v, want %v", err, test.want)
			}
		})
	}
}

func createOrphanedDeleteFixture(t *testing.T, mode DeleteMode) (*PostgresRepository, context.Context, Instance) {
	t.Helper()
	repo, ctx := testRepository(t)
	request := testCreateRequest()
	request.UserID, request.IPv4 = "delete-reconcile-owner", "10.77.0.41"
	request.IdempotencyKey = "delete-reconcile-fixture"
	const instanceID = "00000000-0000-4000-8000-000000000241"
	instance, _, err := repo.ReserveInstance(ctx, testInstance(instanceID, request), request)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SetInstanceState(ctx, instanceID, StateReady, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	const taskID = "00000000-0000-4000-8000-000000000341"
	if _, err := repo.DB.ExecContext(ctx, `INSERT INTO tasks(id) VALUES($1)`, taskID); err != nil {
		t.Fatal(err)
	}
	if _, replayed, err := repo.BeginDeleteOperation(ctx, instanceID, taskID, request.UserID, mode, "delete-reconcile-0001", time.Now().UTC()); err != nil || replayed {
		t.Fatalf("begin delete operation replayed=%v err=%v", replayed, err)
	}
	if err := repo.FinishDeleteOperation(ctx, instanceID, taskID, DeleteUnknown, "executor outcome needs reconciliation", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	instance, err = repo.GetInstance(ctx, instanceID)
	if err != nil || instance.State != StateOrphaned {
		t.Fatalf("orphaned fixture=%+v err=%v", instance, err)
	}
	return repo, ctx, instance
}

func TestReconcileDeleteRequiresVerifiedDHCPReleaseBeforeAccountingSuccess(t *testing.T) {
	repo, ctx, instance := createOrphanedDeleteFixture(t, DeleteKeepDisks)
	network, err := repo.GetNetwork(ctx, instance.NetworkID)
	if err != nil {
		t.Fatal(err)
	}
	before, _, err := repo.GetCapacity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var operations []ExecutorOperation
	executor := deleteReconcileExecutor(func(_ context.Context, request ExecutorRequest) (ExecutorResponse, error) {
		operations = append(operations, request.Operation)
		if request.Operation == ExecutorInspect {
			return ExecutorResponse{Success: true, State: "absent", DataPresent: true}, nil
		}
		if request.Operation != ExecutorReleaseDHCPReservation || request.Network == nil || *request.Network != network.NetworkSpec {
			t.Fatalf("unexpected reconciliation executor request: %+v", request)
		}
		return ExecutorResponse{Success: false, State: "unknown"}, errors.New("network lease could not be verified")
	})
	service := &Service{Repository: repo, Executor: executor}

	if _, err := service.ReconcileDeleteOperation(ctx, hosts.User{ID: "admin", Role: "admin"}, instance.ID); !errors.Is(err, ErrExecutorUnavailable) {
		t.Fatalf("reconciliation error=%v, want executor failure", err)
	}
	if len(operations) != 2 || operations[0] != ExecutorInspect || operations[1] != ExecutorReleaseDHCPReservation {
		t.Fatalf("reconciliation operations=%v, want inspect then address release", operations)
	}
	current, err := repo.GetInstance(ctx, instance.ID)
	if err != nil || current.State != StateOrphaned {
		t.Fatalf("failed address release must keep VM orphaned: %+v err=%v", current, err)
	}
	after, _, err := repo.GetCapacity(ctx)
	if err != nil || after != before {
		t.Fatalf("failed address release changed capacity: before=%+v after=%+v err=%v", before, after, err)
	}
	if _, _, err := repo.ActiveDeleteOperation(ctx, instance.ID); err != nil {
		t.Fatalf("failed address release must preserve active delete operation: %v", err)
	}
}

func TestReconcileDeletePersistsSuccessAfterVerifiedDHCPRelease(t *testing.T) {
	repo, ctx, instance := createOrphanedDeleteFixture(t, DeletePurge)
	network, err := repo.GetNetwork(ctx, instance.NetworkID)
	if err != nil {
		t.Fatal(err)
	}
	var operations []ExecutorOperation
	executor := deleteReconcileExecutor(func(_ context.Context, request ExecutorRequest) (ExecutorResponse, error) {
		operations = append(operations, request.Operation)
		if request.Operation == ExecutorInspect {
			return ExecutorResponse{Success: true, State: "absent", DataPresent: false}, nil
		}
		if request.Operation != ExecutorReleaseDHCPReservation || request.Network == nil || *request.Network != network.NetworkSpec {
			t.Fatalf("unexpected reconciliation executor request: %+v", request)
		}
		return ExecutorResponse{Success: true, State: "address-released"}, nil
	})
	service := &Service{Repository: repo, Executor: executor}

	updated, err := service.ReconcileDeleteOperation(ctx, hosts.User{ID: "admin", Role: "admin"}, instance.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(operations) != 2 || operations[0] != ExecutorInspect || operations[1] != ExecutorReleaseDHCPReservation {
		t.Fatalf("reconciliation operations=%v, want inspect then address release", operations)
	}
	if updated.State != StateDeleted {
		t.Fatalf("verified purge state=%s, want deleted", updated.State)
	}
	capacity, _, err := repo.GetCapacity(ctx)
	if err != nil || capacity.CPUCommitted != 0 || capacity.MemoryCommittedBytes != 0 || capacity.DiskCommittedBytes != 0 {
		t.Fatalf("verified purge capacity=%+v err=%v; want all commitments released", capacity, err)
	}
	var leases int
	if err := repo.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM vmlab_ip_leases WHERE instance_id=$1`, instance.ID).Scan(&leases); err != nil || leases != 0 {
		t.Fatalf("verified purge leases=%d err=%v; want zero", leases, err)
	}
	if _, _, err := repo.ActiveDeleteOperation(ctx, instance.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("verified purge left active delete operation: %v", err)
	}
}

func TestReconcileDeleteRetriesConfirmedPurgeWhenManagedDataRemains(t *testing.T) {
	repo, ctx, instance := createOrphanedDeleteFixture(t, DeletePurge)
	network, err := repo.GetNetwork(ctx, instance.NetworkID)
	if err != nil {
		t.Fatal(err)
	}
	var operations []ExecutorOperation
	executor := deleteReconcileExecutor(func(_ context.Context, request ExecutorRequest) (ExecutorResponse, error) {
		operations = append(operations, request.Operation)
		if request.Operation == ExecutorInspect {
			return ExecutorResponse{Success: true, State: "absent", DataPresent: true}, nil
		}
		if request.Operation != ExecutorPurgeInstance || request.Network == nil || *request.Network != network.NetworkSpec {
			t.Fatalf("unexpected reconciliation executor request: %+v", request)
		}
		return ExecutorResponse{Success: true, State: "purged", DataPresent: false}, nil
	})
	service := &Service{Repository: repo, Executor: executor}
	updated, err := service.ReconcileDeleteOperation(ctx, hosts.User{ID: "admin", Role: "admin"}, instance.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(operations) != 2 || operations[0] != ExecutorInspect || operations[1] != ExecutorPurgeInstance {
		t.Fatalf("reconciliation operations=%v, want inspect then confirmed purge retry", operations)
	}
	if updated.State != StateDeleted {
		t.Fatalf("purge retry returned state=%s, want deleted", updated.State)
	}
}

func TestReconcileDeleteContinuesPurgeWhenGuestStoppedAfterGracefulTimeout(t *testing.T) {
	repo, ctx, instance := createOrphanedDeleteFixture(t, DeletePurge)
	network, err := repo.GetNetwork(ctx, instance.NetworkID)
	if err != nil {
		t.Fatal(err)
	}
	var operations []ExecutorOperation
	executor := deleteReconcileExecutor(func(_ context.Context, request ExecutorRequest) (ExecutorResponse, error) {
		operations = append(operations, request.Operation)
		if request.Operation == ExecutorInspect {
			return ExecutorResponse{Success: true, State: "shut off", DataPresent: true}, nil
		}
		if request.Operation != ExecutorPurgeInstance || request.Network == nil || *request.Network != network.NetworkSpec {
			t.Fatalf("unexpected reconciliation executor request: %+v", request)
		}
		return ExecutorResponse{Success: true, State: "purged", DataPresent: false}, nil
	})
	service := &Service{Repository: repo, Executor: executor}

	updated, err := service.ReconcileDeleteOperation(ctx, hosts.User{ID: "admin", Role: "admin"}, instance.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(operations) != 2 || operations[0] != ExecutorInspect || operations[1] != ExecutorPurgeInstance {
		t.Fatalf("reconciliation operations=%v, want inspect then purge of the verified stopped VM", operations)
	}
	if updated.State != StateDeleted {
		t.Fatalf("verified stopped-VM purge state=%s, want deleted", updated.State)
	}
	capacity, _, err := repo.GetCapacity(ctx)
	if err != nil || capacity.CPUCommitted != 0 || capacity.MemoryCommittedBytes != 0 || capacity.DiskCommittedBytes != 0 {
		t.Fatalf("verified stopped-VM purge capacity=%+v err=%v; want all commitments released", capacity, err)
	}
}

func TestReconcileDeleteRetainsDisksWhenGuestStopped(t *testing.T) {
	repo, ctx, instance := createOrphanedDeleteFixture(t, DeleteKeepDisks)
	network, err := repo.GetNetwork(ctx, instance.NetworkID)
	if err != nil {
		t.Fatal(err)
	}
	var operations []ExecutorOperation
	executor := deleteReconcileExecutor(func(_ context.Context, request ExecutorRequest) (ExecutorResponse, error) {
		operations = append(operations, request.Operation)
		if request.Operation == ExecutorInspect {
			return ExecutorResponse{Success: true, State: "shut off", DataPresent: true}, nil
		}
		if request.Operation != ExecutorRetainInstance || request.Network == nil || *request.Network != network.NetworkSpec {
			t.Fatalf("unexpected reconciliation executor request: %+v", request)
		}
		return ExecutorResponse{Success: true, State: "retained", DataPresent: true}, nil
	})
	service := &Service{Repository: repo, Executor: executor}

	updated, err := service.ReconcileDeleteOperation(ctx, hosts.User{ID: "admin", Role: "admin"}, instance.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(operations) != 2 || operations[0] != ExecutorInspect || operations[1] != ExecutorRetainInstance {
		t.Fatalf("reconciliation operations=%v, want inspect then retain of verified stopped VM", operations)
	}
	if updated.State != StateRetained {
		t.Fatalf("verified stopped-VM retain state=%s, want retained", updated.State)
	}
	capacity, _, err := repo.GetCapacity(ctx)
	if err != nil || capacity.CPUCommitted != 0 || capacity.MemoryCommittedBytes != 0 || capacity.DiskCommittedBytes != instance.DiskBytes {
		t.Fatalf("verified stopped-VM retain capacity=%+v err=%v; want compute released and disk retained", capacity, err)
	}
}
