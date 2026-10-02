package vmlab

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/google/uuid"
)

type DeleteRequest struct {
	Mode           DeleteMode `json:"mode"`
	Confirm        bool       `json:"confirm"`
	IdempotencyKey string     `json:"idempotencyKey"`
}

type hostRecordCleaner interface {
	DeleteIfPresent(context.Context, string) error
}

type hostRecordLookup interface {
	Get(string) (hosts.Host, error)
}

func (s *Service) RemoveWorkspaceHostRecord(ctx context.Context, actor hosts.User, instanceID string, confirm bool) (Instance, error) {
	if s == nil || s.Repository == nil || strings.TrimSpace(actor.ID) == "" {
		return Instance{}, ErrUnavailable
	}
	if !confirm {
		return Instance{}, ErrInvalidInput
	}
	instance, err := s.Repository.GetInstance(ctx, instanceID)
	if err != nil {
		return Instance{}, err
	}
	if actor.Role != "admin" && actor.ID != instance.UserID {
		return Instance{}, hosts.ErrDenied
	}
	if instance.HostID == "" {
		return Instance{}, ErrConflict
	}
	cleaner, ok := s.HostManager.(hostRecordCleaner)
	if !ok {
		return Instance{}, ErrUnavailable
	}
	previousState := instance.State
	if err := s.Repository.UnlinkWorkspaceHost(ctx, instance.ID, instance.HostID, s.now()); err != nil {
		return Instance{}, err
	}
	if err := cleaner.DeleteIfPresent(ctx, instance.HostID); err != nil {
		if restoreErr := s.Repository.RestoreWorkspaceHostLink(context.Background(), instance.ID, instance.HostID, previousState, s.now()); restoreErr != nil {
			_ = s.Repository.SetInstanceState(context.Background(), instance.ID, StateOrphaned, "Host record removal failed and the VM link needs reconciliation", s.now())
		}
		return Instance{}, err
	}
	updated, err := s.Repository.GetInstance(ctx, instance.ID)
	if err == nil {
		audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.host-record.remove", Target: instance.ID, HostID: instance.HostID, Outcome: "success", Message: "Host workspace record removed; VM and disks were not changed"})
	}
	return updated, err
}

func (s *Service) RestoreWorkspaceHostRecord(ctx context.Context, actor hosts.User, instanceID string, confirm bool) (Instance, error) {
	if s == nil || s.Repository == nil || s.Credentials == nil || s.HostManager == nil || s.HostGrants == nil || s.GuestVerifier == nil || strings.TrimSpace(actor.ID) == "" {
		return Instance{}, ErrUnavailable
	}
	if !confirm {
		return Instance{}, ErrInvalidInput
	}
	instance, err := s.Repository.GetInstance(ctx, instanceID)
	if err != nil {
		return Instance{}, err
	}
	if actor.Role != "admin" && actor.ID != instance.UserID {
		return Instance{}, hosts.ErrDenied
	}
	if instance.HostID != "" || instance.State != StateRunning && instance.State != StateReady {
		return Instance{}, ErrConflict
	}
	secret, err := s.Credentials.ResolveForUser(instance.CredentialID, instance.UserID, actor.Role)
	if err != nil || secret.Username != instance.Username || secret.PrivateKey == "" {
		return Instance{}, ErrCredentialNotUsable
	}
	verifyCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	err = s.GuestVerifier.VerifyGuest(verifyCtx, instance.IPv4, 22, instance.Username, secret.PrivateKey)
	cancel()
	if err != nil {
		return Instance{}, fmt.Errorf("%w: %w", ErrGuestNotReady, err)
	}
	hostID := "host-vm-" + instance.ID
	host := hosts.Host{ID: hostID, Name: instance.Name, Address: instance.IPv4, SSHPort: 22, RDPPort: 3389, OS: "ubuntu", Environment: "virtual", MonitorType: "auto", ConnectionMode: "direct", CredentialID: instance.CredentialID, Enabled: true}
	if existing, lookupOK := s.HostManager.(hostRecordLookup); lookupOK {
		if saved, lookupErr := existing.Get(hostID); lookupErr == nil {
			if saved.Address != host.Address || saved.CredentialID != host.CredentialID {
				return Instance{}, ErrConflict
			}
		} else if errors.Is(lookupErr, hosts.ErrHostNotFound) {
			if _, createErr := s.HostManager.Create(ctx, host); createErr != nil {
				return Instance{}, createErr
			}
		} else {
			return Instance{}, lookupErr
		}
	} else if _, err := s.HostManager.Create(ctx, host); err != nil {
		return Instance{}, err
	}
	if err := s.HostGrants.GrantHost(ctx, instance.UserID, hostID); err != nil {
		return Instance{}, ErrHostRegistration
	}
	if err := s.Repository.MarkInstanceReady(ctx, instance.ID, hostID, s.now()); err != nil {
		_ = s.Repository.SetInstanceState(context.Background(), instance.ID, StateOrphaned, "Host 已重建但 VM 工作台链接未能持久化", s.now())
		return Instance{}, err
	}
	updated, err := s.Repository.GetInstance(ctx, instance.ID)
	if err == nil {
		audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.host-record.restore", Target: instance.ID, HostID: hostID, Outcome: "success", Message: "guest SSH was verified and Host workspace registration restored"})
	}
	return updated, err
}

func (s *Service) ManageWorkspaceHostRecord(ctx context.Context, actor hosts.User, instanceID, action string, confirm bool) (Instance, error) {
	switch action {
	case "remove":
		return s.RemoveWorkspaceHostRecord(ctx, actor, instanceID, confirm)
	case "restore":
		return s.RestoreWorkspaceHostRecord(ctx, actor, instanceID, confirm)
	default:
		return Instance{}, ErrInvalidInput
	}
}

// StartDeleteOperation removes the VM definition and either retains or purges
// its managed disks. Both modes require explicit confirmation and a durable
// Task Center record; a database row is never treated as proof of teardown.
func (s *Service) StartDeleteOperation(ctx context.Context, actor hosts.User, instanceID string, request DeleteRequest) (taskcenter.Task, Instance, error) {
	if s == nil || s.Repository == nil || s.Tasks == nil || s.Executor == nil || strings.TrimSpace(actor.ID) == "" {
		return taskcenter.Task{}, Instance{}, ErrUnavailable
	}
	if !request.Confirm || !validDeleteMode(request.Mode) || !idempotencyPattern.MatchString(request.IdempotencyKey) {
		return taskcenter.Task{}, Instance{}, ErrInvalidInput
	}
	instance, err := s.Repository.GetInstance(ctx, instanceID)
	if err != nil {
		return taskcenter.Task{}, Instance{}, err
	}
	if actor.Role != "admin" && actor.ID != instance.UserID {
		return taskcenter.Task{}, Instance{}, hosts.ErrDenied
	}
	if err := s.validateOrphanedCreateForDelete(ctx, actor, instance); err != nil {
		return taskcenter.Task{}, Instance{}, err
	}
	if instance.HostID != "" {
		if _, ok := s.HostManager.(hostRecordCleaner); !ok {
			return taskcenter.Task{}, Instance{}, ErrUnavailable
		}
	}
	taskID := uuid.NewSHA1(uuid.NameSpaceURL, []byte("server-panel:vmlab:delete-task:"+actor.ID+":"+string(request.Mode)+":"+request.IdempotencyKey)).String()
	if replayed, findErr := s.Repository.FindDeleteOperation(ctx, instance.ID, taskID, request.Mode, actor.ID+":"+string(request.Mode)+":"+request.IdempotencyKey); findErr != nil {
		return taskcenter.Task{}, Instance{}, findErr
	} else if replayed {
		existing, getErr := s.Tasks.Get(ctx, actor.ID, actor.Role, taskID)
		return existing, instance, getErr
	}
	name := "移除虚拟机并保留磁盘 " + instance.Name
	if request.Mode == DeletePurge {
		name = "彻底删除虚拟机及磁盘 " + instance.Name
	}
	sourceID := "delete:" + string(request.Mode) + ":" + instance.ID
	task, err := s.Tasks.Create(ctx, taskcenter.Task{ID: taskID, UserID: actor.ID, HostID: instance.HostID, Source: taskcenter.SourceVMLab, SourceID: sourceID, Name: name, Message: "等待核对 libvirt 与磁盘实况"})
	if err != nil {
		return taskcenter.Task{}, Instance{}, err
	}
	operationKey := actor.ID + ":" + string(request.Mode) + ":" + request.IdempotencyKey
	// Authorization is enforced above. The repository independently binds the
	// destructive claim to the instance's persisted owner; the task remains
	// attributed to the actor who requested the operation.
	claimed, replayed, err := s.Repository.BeginDeleteOperation(ctx, instance.ID, task.ID, instance.UserID, request.Mode, operationKey, s.now())
	if err != nil {
		_, _ = s.Tasks.Transition(context.Background(), actor.ID, "admin", task.ID, taskcenter.Failed, safeCreateError(err))
		return taskcenter.Task{}, Instance{}, err
	}
	if replayed {
		existing, getErr := s.Tasks.Get(ctx, actor.ID, actor.Role, task.ID)
		return existing, claimed, getErr
	}
	if err := s.Tasks.Run(ctx, task, func(workerCtx context.Context) error {
		return s.runDeleteOperation(workerCtx, actor, task, claimed, request.Mode)
	}); err != nil && !errors.Is(err, taskcenter.ErrAlreadyRunning) {
		_ = s.Repository.FinishDeleteOperation(context.Background(), instance.ID, task.ID, DeleteUnknown, "Task Center 未能接管删除任务；请核对实际状态", s.now())
		_, _ = s.Tasks.Transition(context.Background(), actor.ID, "admin", task.ID, taskcenter.Failed, "Task Center 未能启动删除任务；实例需要实况核对")
		return taskcenter.Task{}, claimed, err
	}
	audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.instance.delete", Target: instance.ID, HostID: instance.HostID, Outcome: "accepted", Message: "confirmed VM deletion task accepted"})
	return task, claimed, nil
}

// A terminal failed create can leave a stopped libvirt domain behind. Allow
// its owner to use the normal tracked delete path only when the original
// Task Center record matches this exact instance; the executor then checks
// actual domain state before any deletion side effect.
func (s *Service) validateOrphanedCreateForDelete(ctx context.Context, actor hosts.User, instance Instance) error {
	if instance.State != StateOrphaned {
		return nil
	}
	if s == nil || s.Tasks == nil || instance.HostID != "" || instance.TaskID == "" {
		return ErrConflict
	}
	createTask, err := s.Tasks.Get(ctx, actor.ID, actor.Role, instance.TaskID)
	if err != nil || createTask.Source != taskcenter.SourceVMLab || createTask.SourceID != "create:"+instance.ID {
		return ErrConflict
	}
	switch createTask.Status {
	case taskcenter.Failed, taskcenter.Cancelled, taskcenter.Interrupted:
		return nil
	default:
		return ErrConflict
	}
}

func (s *Service) runDeleteOperation(ctx context.Context, actor hosts.User, task taskcenter.Task, instance Instance, mode DeleteMode) error {
	stage := func(sequence int, name, status, message string, progress int) error {
		finished := time.Time{}
		if status == "success" || status == "failed" {
			finished = s.now()
		}
		if _, err := s.Tasks.SetStage(ctx, actor.ID, actor.Role, taskcenter.Stage{TaskID: task.ID, Sequence: sequence, Name: name, Status: status, Progress: progress, Message: message, StartedAt: s.now(), FinishedAt: finished}); err != nil {
			return err
		}
		_, err := s.Tasks.UpdateFields(ctx, actor.ID, actor.Role, task.ID, taskcenter.Running, progress, message, "")
		return err
	}
	unknown := func(message string) error {
		_ = s.Repository.FinishDeleteOperation(context.Background(), instance.ID, task.ID, DeleteUnknown, message, s.now())
		_ = stage(4, "核对删除结果", "failed", message, 80)
		audit.RecordBestEffort(context.Background(), s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.instance.delete", Target: instance.ID, HostID: instance.HostID, Outcome: "unverified", Message: "VM deletion result is uncertain; resource budget was retained"})
		return errors.New("虚拟机删除结果未能核实；资源仍保留，请先核对实况")
	}
	if err := stage(1, "读取虚拟机实况", "running", "正在读取 libvirt 域和受管磁盘状态", 10); err != nil {
		return err
	}
	actual, err := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorInspect, InstanceID: instance.ID})
	if err != nil || !actual.Success {
		return unknown("libvirt 实况读取失败；为避免重复删除，实例标记为待核对")
	}
	if actual.State == "running" {
		if err := stage(2, "正常关闭客户机", "running", "虚拟机仍在运行，正在请求正常关机", 30); err != nil {
			return err
		}
		stopped, stopErr := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorStop, InstanceID: instance.ID})
		if errors.Is(stopErr, context.DeadlineExceeded) || errors.Is(stopErr, ErrExecutorUnavailable) || (stopErr == nil && stopped.Success && strings.EqualFold(stopped.State, "running")) {
			if err := stage(2, "等待客户机正常关闭", "running", "关机结果尚未确认，正在核实实际状态；确认停止后将自动完成删除，不会强制断电", 35); err != nil {
				return err
			}
			stopped, stopErr = s.waitForDeleteShutdown(ctx, instance.ID, 2*time.Minute, 2*time.Second)
		}
		if stopErr != nil || !stopped.Success || !executorStopped(stopped.State) {
			return unknown("客户机未能确认正常关闭；没有清理磁盘或释放资源")
		}
		actual = stopped
	} else if !executorStopped(actual.State) && !strings.EqualFold(actual.State, "absent") {
		return unknown("libvirt 返回未知状态；没有清理磁盘或释放资源")
	}
	if err := stage(2, "确认虚拟机已停止", "success", "已确认客户机停止或域定义不存在", 45); err != nil {
		return err
	}
	operation := ExecutorRetainInstance
	if mode == DeletePurge {
		operation = ExecutorPurgeInstance
	}
	if err := stage(3, "移除虚拟机定义", "running", "正在调用受控执行器处理域定义与磁盘", 60); err != nil {
		return err
	}
	network, networkErr := s.Repository.GetNetwork(ctx, instance.NetworkID)
	if networkErr != nil {
		return unknown("实例关联的受管网络配置无法读取；没有继续释放网络或磁盘资源")
	}
	result, callErr := s.Executor.Call(ctx, ExecutorRequest{Operation: operation, InstanceID: instance.ID, Network: &network.NetworkSpec})
	if callErr != nil || !result.Success {
		return unknown("受控执行器未确认删除完成；虚拟机记录与资源预算仍保留")
	}
	if mode == DeleteKeepDisks && (result.State != "retained" || !result.DataPresent) {
		return unknown("虚拟机域已移除，但受管磁盘未确认保留")
	}
	if mode == DeletePurge && (result.State != "purged" || result.DataPresent) {
		return unknown("虚拟机删除后仍检测到受管磁盘")
	}
	if instance.HostID != "" {
		cleaner := s.HostManager.(hostRecordCleaner)
		if err := cleaner.DeleteIfPresent(ctx, instance.HostID); err != nil {
			return unknown("虚拟机资源已处理，但工作台 Host 记录尚未移除")
		}
	}
	if err := stage(4, "提交资源对账", "running", "实际状态已确认，正在原子更新主机、IP 与容量账", 90); err != nil {
		return err
	}
	outcome := DeleteRetained
	if mode == DeletePurge {
		outcome = DeletePurged
	}
	if err := s.Repository.FinishDeleteOperation(ctx, instance.ID, task.ID, outcome, "", s.now()); err != nil {
		return unknown("虚拟机实况已处理，但 PostgreSQL 资源账未能提交")
	}
	audit.RecordBestEffort(context.Background(), s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.instance.delete", Target: instance.ID, HostID: instance.HostID, Outcome: "success", Message: map[DeleteMode]string{DeleteKeepDisks: "VM definition and Host were removed; disks retained; compute and IP released", DeletePurge: "VM definition, managed disks and Host were removed; all commitments released"}[mode]})
	return nil
}

// ReconcileDeleteOperation compares PostgreSQL intent with executor state and
// resumes only the already-confirmed delete mode. A stopped domain can still
// need a controlled retain/purge call to undefine it; a running or unknown
// domain is never mutated by reconciliation.
func (s *Service) ReconcileDeleteOperation(ctx context.Context, actor hosts.User, instanceID string) (Instance, error) {
	if s == nil || s.Repository == nil || s.Executor == nil || strings.TrimSpace(actor.ID) == "" {
		return Instance{}, ErrUnavailable
	}
	instance, err := s.Repository.GetInstance(ctx, instanceID)
	if err != nil {
		return Instance{}, err
	}
	if actor.Role != "admin" && actor.ID != instance.UserID {
		return Instance{}, hosts.ErrDenied
	}
	if instance.State != StateOrphaned {
		return Instance{}, ErrConflict
	}
	taskID, mode, err := s.Repository.ActiveDeleteOperation(ctx, instance.ID)
	if errors.Is(err, ErrNotFound) {
		return Instance{}, ErrConflict
	}
	if err != nil {
		return Instance{}, err
	}
	actual, err := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorInspect, InstanceID: instance.ID})
	if err != nil || !actual.Success || (actual.State != "absent" && !executorStopped(actual.State)) {
		return Instance{}, ErrExecutorUnavailable
	}
	if mode == DeleteKeepDisks && !actual.DataPresent {
		return Instance{}, ErrConflict
	}
	network, err := s.Repository.GetNetwork(ctx, instance.NetworkID)
	if err != nil {
		return Instance{}, ErrUnavailable
	}
	if executorStopped(actual.State) {
		operation := ExecutorRetainInstance
		wantState := "retained"
		if mode == DeletePurge {
			operation = ExecutorPurgeInstance
			wantState = "purged"
		}
		processed, processErr := s.Executor.Call(ctx, ExecutorRequest{Operation: operation, InstanceID: instance.ID, Network: &network.NetworkSpec})
		if processErr != nil || !processed.Success || processed.State != wantState || (mode == DeleteKeepDisks && !processed.DataPresent) || (mode == DeletePurge && processed.DataPresent) {
			return Instance{}, ErrExecutorUnavailable
		}
	} else if mode == DeletePurge && actual.DataPresent {
		purged, purgeErr := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorPurgeInstance, InstanceID: instance.ID, Network: &network.NetworkSpec})
		if purgeErr != nil || !purged.Success || purged.State != "purged" || purged.DataPresent {
			return Instance{}, ErrExecutorUnavailable
		}
	} else {
		released, releaseErr := s.Executor.Call(ctx, ExecutorRequest{Operation: ExecutorReleaseDHCPReservation, InstanceID: instance.ID, Network: &network.NetworkSpec})
		if releaseErr != nil || !released.Success || released.State != "address-released" {
			return Instance{}, ErrExecutorUnavailable
		}
	}
	if instance.HostID != "" {
		cleaner, ok := s.HostManager.(hostRecordCleaner)
		if !ok {
			return Instance{}, ErrUnavailable
		}
		if err := cleaner.DeleteIfPresent(ctx, instance.HostID); err != nil {
			return Instance{}, ErrUnavailable
		}
	}
	outcome := DeleteRetained
	if mode == DeletePurge {
		outcome = DeletePurged
	}
	if err := s.Repository.FinishDeleteOperation(ctx, instance.ID, taskID, outcome, "", s.now()); err != nil {
		return Instance{}, fmt.Errorf("persist deletion reconciliation: %w", err)
	}
	updated, err := s.Repository.GetInstance(ctx, instance.ID)
	if err == nil {
		audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "vmlab.instance.delete.reconcile", Target: instance.ID, HostID: instance.HostID, Outcome: "success", Message: "verified deletion was reconciled from libvirt and managed disk state"})
	}
	return updated, err
}
