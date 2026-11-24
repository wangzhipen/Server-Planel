package vmlab

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/google/uuid"
)

type TaskAdapter struct{ Service *Service }

func (a TaskAdapter) Cancel(ctx context.Context, task taskcenter.Task) (taskcenter.Task, error) {
	if a.Service == nil || a.Service.Tasks == nil || task.Source != taskcenter.SourceVMLab {
		return taskcenter.Task{}, taskcenter.ErrNotCancellable
	}
	if task.Status == taskcenter.Queued {
		if instanceID, _, ok := deleteTaskInstance(task.SourceID); ok {
			updated, err := a.Service.Tasks.Transition(ctx, task.UserID, "admin", task.ID, taskcenter.Cancelled, "删除任务在执行器产生副作用前取消")
			if err != nil {
				return taskcenter.Task{}, err
			}
			if err := a.Service.Repository.CancelDeleteOperation(ctx, instanceID, task.ID, time.Now().UTC()); err != nil {
				_ = a.Service.Repository.SetInstanceState(context.Background(), instanceID, StateOrphaned, "删除任务已取消但 PostgreSQL 预留未能恢复", time.Now().UTC())
				return taskcenter.Task{}, err
			}
			return updated, nil
		}
		if instanceID, ok := createTaskInstanceID(task.SourceID); ok {
			updated, err := a.Service.Tasks.Transition(ctx, task.UserID, "admin", task.ID, taskcenter.Cancelled, "任务已取消")
			if err != nil {
				return taskcenter.Task{}, err
			}
			if err := a.Service.Repository.ReleaseUnstartedReservation(ctx, instanceID, "创建任务在执行器产生副作用前取消", time.Now().UTC()); err != nil && !errors.Is(err, ErrNotFound) {
				_ = a.Service.Repository.SetInstanceState(context.Background(), instanceID, StateOrphaned, "已取消任务的预留资源未能确认回收", time.Now().UTC())
				return taskcenter.Task{}, ErrUnavailable
			}
			return updated, nil
		}
		if instanceID, operation, ok := powerTaskInstance(task.SourceID); ok {
			updated, err := a.Service.Tasks.Transition(ctx, task.UserID, "admin", task.ID, taskcenter.Cancelled, "任务已取消")
			if err != nil {
				return taskcenter.Task{}, err
			}
			outcome := PowerReady
			if operation == PowerStart {
				outcome = PowerStopped
			} else if instance, getErr := a.Service.Repository.GetInstance(ctx, instanceID); getErr == nil && instance.State == StateRunning {
				outcome = PowerRunning
			}
			if err := a.Service.Repository.FinishPowerOperation(ctx, instanceID, task.ID, outcome, "电源操作在副作用执行前取消", time.Now().UTC()); err != nil {
				_ = a.Service.Repository.SetInstanceState(context.Background(), instanceID, StateOrphaned, "任务已取消，但电源操作预留未能核对", time.Now().UTC())
				return taskcenter.Task{}, err
			}
			return updated, nil
		}
		return a.Service.Tasks.Transition(ctx, task.UserID, "admin", task.ID, taskcenter.Cancelled, "任务已取消")
	}
	if _, _, ok := powerTaskInstance(task.SourceID); ok {
		// Once a start/stop/restart task is running, interrupting the Unix request could
		// leave the domain mutation ambiguous. Let it finish and inspect libvirt.
		return taskcenter.Task{}, taskcenter.ErrNotCancellable
	}
	if _, _, ok := deleteTaskInstance(task.SourceID); ok {
		// Once deletion enters the worker, it may already have stopped/undefined
		// the domain. Cancellation would hide an ambiguous destructive result.
		return taskcenter.Task{}, taskcenter.ErrNotCancellable
	}
	if instanceID, ok := createTaskInstanceID(task.SourceID); ok {
		instance, err := a.Service.Repository.GetInstance(ctx, instanceID)
		if err != nil || instance.State != StateReserved {
			return taskcenter.Task{}, taskcenter.ErrNotCancellable
		}
	}
	if !a.Service.Tasks.CancelExecution(task.ID) {
		return taskcenter.Task{}, taskcenter.ErrNotCancellable
	}
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for {
		current, err := a.Service.Tasks.Get(ctx, task.UserID, "admin", task.ID)
		if err == nil && current.Terminal() {
			return current, nil
		}
		select {
		case <-ctx.Done():
			return taskcenter.Task{}, ctx.Err()
		case <-deadline.C:
			return taskcenter.Task{}, taskcenter.ErrNotCancellable
		case <-ticker.C:
		}
	}
}

func (a TaskAdapter) Retry(ctx context.Context, actor hosts.User, previous, reserved taskcenter.Task) (taskcenter.Task, error) {
	if a.Service == nil || a.Service.Tasks == nil || previous.Source != taskcenter.SourceVMLab || previous.SourceID == "" {
		return taskcenter.Task{}, taskcenter.ErrInvalidTask
	}
	if _, ok := createTaskInstanceID(previous.SourceID); ok || !strings.HasPrefix(previous.SourceID, "image-download:") {
		return taskcenter.Task{}, taskcenter.ErrNotCancellable
	}
	if err := a.Service.runImageDownload(ctx, reserved, actor); err != nil {
		return taskcenter.Task{}, err
	}
	return reserved, nil
}

func (a TaskAdapter) RecoverInterrupted(ctx context.Context, actor hosts.User, task taskcenter.Task) (taskcenter.Task, error) {
	if a.Service == nil || task.Source != taskcenter.SourceVMLab {
		return taskcenter.Task{}, taskcenter.ErrInvalidTask
	}
	if instanceID, ok := createTaskInstanceID(task.SourceID); ok {
		instance, err := a.Service.Repository.GetInstance(ctx, instanceID)
		if err == nil && instance.State != StateReady && instance.State != StateStopped && instance.State != StateFailed {
			_ = a.Service.Repository.SetInstanceState(ctx, instanceID, StateOrphaned, "面板重启期间创建中断；恢复前需核对 libvirt 实际状态", time.Now().UTC())
		}
	}
	if instanceID, _, ok := powerTaskInstance(task.SourceID); ok {
		_ = a.Service.Repository.SetInstanceState(ctx, instanceID, StateOrphaned, "面板重启期间电源操作中断；执行前必须核对 libvirt 实际状态", time.Now().UTC())
	}
	if instanceID, _, ok := deleteTaskInstance(task.SourceID); ok {
		if task.Status == taskcenter.Queued {
			if err := a.Service.Repository.CancelDeleteOperation(ctx, instanceID, task.ID, time.Now().UTC()); err == nil {
				return a.Service.Tasks.Transition(ctx, task.UserID, "admin", task.ID, taskcenter.Cancelled, "面板重启前删除尚未开始，已安全撤销预留")
			}
		}
		_ = a.Service.Repository.SetInstanceState(ctx, instanceID, StateOrphaned, "面板重启期间删除操作中断；必须核对域和磁盘实况后再结算", time.Now().UTC())
	}
	// Boot recovery never retries a mutating libvirt request whose outcome may
	// have been accepted before the process stopped. For create/power tasks whose
	// instance was already marked orphaned above, transition the Queued task to
	// Interrupted so reconciliation and deletion are not deadlocked.
	_, isCreate := createTaskInstanceID(task.SourceID)
	_, _, isPower := powerTaskInstance(task.SourceID)
	if task.Status == taskcenter.Queued && !isCreate && !isPower {
		return task, nil
	}
	message := "系统重启期间官方镜像下载中断，可安全核对后重试"
	if _, ok := createTaskInstanceID(task.SourceID); ok {
		message = "面板重启期间 VM 创建任务中断；实例状态已标记待核对，不会自动重复创建"
	} else if _, _, ok := powerTaskInstance(task.SourceID); ok {
		message = "面板重启期间 VM 电源操作中断；实例状态已标记待核对，不会自动重复执行"
	} else if _, _, ok := deleteTaskInstance(task.SourceID); ok {
		message = "面板重启期间 VM 删除操作中断；实例状态已标记待核对，不会自动重复删除"
	}
	updated, err := a.Service.Tasks.Transition(ctx, task.UserID, "admin", task.ID, taskcenter.Interrupted, message)
	if errors.Is(err, taskcenter.ErrInvalidTransition) {
		return taskcenter.Task{}, err
	}
	return updated, err
}

func deleteTaskInstance(sourceID string) (string, DeleteMode, bool) {
	parts := strings.Split(sourceID, ":")
	if len(parts) != 3 || parts[0] != "delete" {
		return "", "", false
	}
	mode := DeleteMode(parts[1])
	if !validDeleteMode(mode) {
		return "", "", false
	}
	parsed, err := uuid.Parse(parts[2])
	if err != nil || parsed.String() != parts[2] {
		return "", "", false
	}
	return parsed.String(), mode, true
}

func powerTaskInstance(sourceID string) (string, PowerOperation, bool) {
	parts := strings.Split(sourceID, ":")
	if len(parts) != 3 || parts[0] != "power" {
		return "", "", false
	}
	operation := PowerOperation(parts[1])
	if operation != PowerStart && operation != PowerStop && operation != PowerRestart {
		return "", "", false
	}
	parsed, err := uuid.Parse(parts[2])
	if err != nil || parsed.String() != parts[2] {
		return "", "", false
	}
	return parsed.String(), operation, true
}

func createTaskInstanceID(sourceID string) (string, bool) {
	instanceID, ok := strings.CutPrefix(sourceID, "create:")
	parsed, err := uuid.Parse(instanceID)
	if !ok || err != nil || parsed.String() != instanceID {
		return "", false
	}
	return instanceID, true
}
