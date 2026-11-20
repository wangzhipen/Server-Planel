package backupcenter

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/google/uuid"
)

// Cancel implements taskcenter.SourceAdapter. A cancel request is accepted
// only while the operation is before an unsafe write boundary; the worker
// then observes the shared context and owns final cleanup/state transition.
func (s *Service) Cancel(ctx context.Context, task taskcenter.Task) (taskcenter.Task, error) {
	source, err := taskcenter.DecodeBackupSource(task.SourceID)
	if err != nil {
		return taskcenter.Task{}, err
	}
	if source.Operation == "rollback" {
		return taskcenter.Task{}, ErrNotCancellable
	}
	if source.Operation == "backup" {
		job, getErr := s.Repository.GetBackupJob(ctx, source.BackupJobID)
		if getErr != nil {
			return taskcenter.Task{}, getErr
		}
		if job.State == ArtifactCancelling || job.State == ArtifactCancelled {
			return task, nil
		}
		if !job.Cancellable || !canCancelBackup(job.State) {
			return taskcenter.Task{}, ErrNotCancellable
		}
		item, getErr := s.Repository.GetArtifact(ctx, job.ArtifactID)
		if getErr != nil {
			return taskcenter.Task{}, getErr
		}
		expectedItemState, expectedJobState := item.State, job.State
		item.State = ArtifactCancelling
		job.FailureStage = job.Phase
		job.State, job.Phase, job.Cancellable = ArtifactCancelling, "cancelling", false
		job.UpdatedAt = s.now()
		if err = s.saveArtifactIfState(ctx, item, expectedItemState); err != nil {
			return taskcenter.Task{}, err
		}
		if err = s.saveBackupJobIfState(ctx, job, expectedJobState); err != nil {
			return taskcenter.Task{}, err
		}
		requested, requestErr := s.Tasks.RequestCancel(ctx, task.UserID, "admin", task.ID)
		if requestErr != nil && !errors.Is(requestErr, taskcenter.ErrInvalidTransition) {
			return taskcenter.Task{}, requestErr
		}
		if task.Status == taskcenter.Running || task.Status == taskcenter.Paused {
			requested, requestErr = s.Tasks.Transition(ctx, task.UserID, "admin", task.ID, taskcenter.Cancelling, "备份正在安全取消")
			if requestErr != nil {
				return taskcenter.Task{}, requestErr
			}
		}
		running := s.Tasks.CancelExecution(task.ID)
		s.auditTask(task, "backup.cancel", "success", "backup cancellation requested")
		if !running {
			return s.finalizeQueuedBackupCancel(ctx, task, job, item)
		}
		if requested.ID != "" {
			return requested, nil
		}
		return task, nil
	}
	if source.Operation == "restore" {
		job, getErr := s.Repository.GetRestoreJob(ctx, source.RestoreJobID)
		if getErr != nil {
			return taskcenter.Task{}, getErr
		}
		if job.State == RestoreCancelling || job.State == RestoreCancelled {
			return task, nil
		}
		if !job.Cancellable || !canCancelRestore(job.State) {
			return taskcenter.Task{}, ErrNotCancellable
		}
		expectedState := job.State
		job.FailureStage = job.Phase
		job.State, job.Phase, job.Cancellable = RestoreCancelling, "cancelling", false
		job.UpdatedAt = s.now()
		if err = s.saveRestoreJobIfState(ctx, job, expectedState); err != nil {
			return taskcenter.Task{}, err
		}
		requested, requestErr := s.Tasks.RequestCancel(ctx, task.UserID, "admin", task.ID)
		if requestErr != nil && !errors.Is(requestErr, taskcenter.ErrInvalidTransition) {
			return taskcenter.Task{}, requestErr
		}
		if task.Status == taskcenter.Running || task.Status == taskcenter.Paused {
			requested, requestErr = s.Tasks.Transition(ctx, task.UserID, "admin", task.ID, taskcenter.Cancelling, "恢复正在安全取消")
			if requestErr != nil {
				return taskcenter.Task{}, requestErr
			}
		}
		running := s.Tasks.CancelExecution(task.ID)
		s.auditTask(task, "restore.cancel", "success", "restore cancellation requested")
		if requested.ID != "" {
			if !running {
				return s.finalizeQueuedRestoreCancel(ctx, task, job)
			}
			return requested, nil
		}
		if !running {
			return s.finalizeQueuedRestoreCancel(ctx, task, job)
		}
		return task, nil
	}
	return taskcenter.Task{}, taskcenter.ErrInvalidTask
}

func (s *Service) finalizeQueuedBackupCancel(ctx context.Context, task taskcenter.Task, job BackupJob, item Artifact) (taskcenter.Task, error) {
	item.State, job.State, job.Phase, job.Cancellable = ArtifactCancelled, ArtifactCancelled, "cancelled", false
	job.Progress = 100
	job.UpdatedAt = s.now()
	_ = os.Remove(item.Path)
	if err := s.Repository.SaveArtifact(ctx, item); err != nil {
		return taskcenter.Task{}, err
	}
	if err := s.Repository.SaveBackupJob(ctx, job); err != nil {
		return taskcenter.Task{}, err
	}
	updated, err := s.Tasks.Transition(ctx, task.UserID, "admin", task.ID, taskcenter.Cancelled, "备份已取消")
	return updated, err
}

func (s *Service) finalizeQueuedRestoreCancel(ctx context.Context, task taskcenter.Task, job RestoreJob) (taskcenter.Task, error) {
	job.State, job.Phase, job.Progress, job.Cancellable = RestoreCancelled, "cancelled", 100, false
	job.RecoveryAction, job.Retryable, job.UpdatedAt = RecoveryRetry, true, s.now()
	if err := s.Repository.SaveRestoreJob(ctx, job); err != nil {
		return taskcenter.Task{}, err
	}
	return s.Tasks.Transition(ctx, task.UserID, "admin", task.ID, taskcenter.Cancelled, "恢复已取消")
}

// Retry creates a new attempt and leaves the failed/interrupted execution
// immutable. A fresh plan is generated so storage, credentials and paths are
// revalidated at the retry boundary.
func (s *Service) Retry(ctx context.Context, actor hosts.User, task, reserved taskcenter.Task) (taskcenter.Task, error) {
	if actor.ID == "" || actor.Role == "" {
		return taskcenter.Task{}, ErrRestoreNotAllowed
	}
	source, err := taskcenter.DecodeBackupSource(task.SourceID)
	if err != nil {
		return taskcenter.Task{}, err
	}
	if source.Operation == "backup" {
		job, getErr := s.Repository.GetBackupJob(ctx, source.BackupJobID)
		if getErr != nil {
			return taskcenter.Task{}, getErr
		}
		if job.State == ArtifactFailed && !job.Retryable || job.State != ArtifactFailed && job.State != ArtifactCancelled && job.State != ArtifactInterrupted {
			return taskcenter.Task{}, ErrRetryNotAllowed
		}
		if jobs, listErr := s.Repository.ListBackupJobs(ctx); listErr == nil {
			for _, candidate := range jobs {
				if candidate.RetryOf == job.ID && candidate.TaskID != "" {
					return s.taskForJob(ctx, actor, candidate), nil
				}
			}
		} else {
			return taskcenter.Task{}, listErr
		}
		plan, planErr := s.PlanBackupAs(ctx, actor, PreflightRequest{Source: job.Source, StorageID: job.StorageID})
		if planErr != nil || !plan.CanExecute {
			if planErr == nil {
				planErr = ErrPreflightBlocked
			}
			return taskcenter.Task{}, planErr
		}
		key := "retry:" + job.ID
		item, retried, createErr := s.createBackupAsync(ctx, actor, CreateRequest{Source: job.Source, PlanID: plan.ID, PolicyID: job.PolicyID, StorageID: job.StorageID, Confirm: true, IdempotencyKey: key, Attempt: job.Attempt + 1, RetryOf: job.ID, ParentTaskID: reserved.ID})
		if createErr != nil {
			return taskcenter.Task{}, createErr
		}
		newJob, getErr := s.Repository.GetBackupJob(ctx, backupJobIDFromTask(retried))
		if getErr != nil {
			// The task source remains the source of truth if a custom Store does
			// not expose the generated job id helper below.
			_ = item
			return retried, nil
		}
		newJob.Attempt, newJob.RetryOf = job.Attempt+1, job.ID
		if err = s.Repository.SaveBackupJob(ctx, newJob); err != nil {
			return taskcenter.Task{}, err
		}
		s.auditTask(task, "backup.retry", "success", fmt.Sprintf("backup retry attempt %d", newJob.Attempt))
		return retried, nil
	}
	if source.Operation == "restore" {
		job, getErr := s.Repository.GetRestoreJob(ctx, source.RestoreJobID)
		if getErr != nil {
			return taskcenter.Task{}, getErr
		}
		if job.RecoveryAction != RecoveryRetry || job.ManualInterventionRequired {
			return taskcenter.Task{}, ErrRetryNotAllowed
		}
		if jobs, listErr := s.Repository.ListRestoreJobs(ctx); listErr == nil {
			for _, candidate := range jobs {
				if candidate.RetryOf == job.ID && candidate.TaskID != "" {
					return s.taskForRestore(ctx, actor, candidate), nil
				}
			}
		} else {
			return taskcenter.Task{}, listErr
		}
		_, retried, retryErr := s.ExecuteRestore(ctx, actor, job.ArtifactID, RestoreRequest{TargetPath: job.TargetPath, TargetDatabase: job.TargetDatabase, Confirm: true, Force: job.Force, IdempotencyKey: "retry:" + job.ID, Attempt: job.Attempt + 1, RetryOf: job.ID, ParentTaskID: reserved.ID})
		if retryErr == nil {
			s.auditTask(task, "restore.resume", "success", fmt.Sprintf("restore retry attempt %d", job.Attempt+1))
		}
		return retried, retryErr
	}
	return taskcenter.Task{}, ErrRetryNotAllowed
}

// backupJobIDFromTask extracts the durable BackupJobID from a Task Center
// payload. It is kept on Task as JSON instead of exposing a second task table.
func backupJobIDFromTask(t taskcenter.Task) string {
	source, err := taskcenter.DecodeBackupSource(t.SourceID)
	if err != nil {
		return ""
	}
	return source.BackupJobID
}

func (s *Service) RecoverInterrupted(ctx context.Context, actor hosts.User, task taskcenter.Task) (taskcenter.Task, error) {
	source, err := taskcenter.DecodeBackupSource(task.SourceID)
	if err != nil {
		return taskcenter.Task{}, err
	}
	if source.Operation == "backup" {
		job, getErr := s.Repository.GetBackupJob(ctx, source.BackupJobID)
		if getErr != nil {
			return taskcenter.Task{}, getErr
		}
		item, itemErr := s.Repository.GetArtifact(ctx, job.ArtifactID)
		if itemErr != nil {
			return taskcenter.Task{}, itemErr
		}
		if job.State == ArtifactSucceeded || item.State == ArtifactSucceeded || job.Checkpoint == CheckpointCompleted {
			job.State, job.Phase, job.Progress, job.Cancellable, job.Checkpoint = ArtifactSucceeded, "completed", 100, false, CheckpointCompleted
			item.State = ArtifactSucceeded
			if saveErr := s.Repository.SaveArtifact(ctx, item); saveErr != nil {
				return taskcenter.Task{}, saveErr
			}
			if saveErr := s.Repository.SaveBackupJob(ctx, job); saveErr != nil {
				return taskcenter.Task{}, saveErr
			}
			if task.Terminal() {
				return task, nil
			}
			if task.Status == taskcenter.Queued {
				if _, transitionErr := s.Tasks.Transition(ctx, task.UserID, "admin", task.ID, taskcenter.Running, "恢复已确认备份已完成"); transitionErr != nil {
					return taskcenter.Task{}, transitionErr
				}
			}
			updated, transitionErr := s.Tasks.Transition(ctx, task.UserID, "admin", task.ID, taskcenter.Success, "备份已完成，恢复任务状态已对齐")
			return updated, transitionErr
		}
		if (job.State == ArtifactFailed || job.State == ArtifactCancelled || job.State == ArtifactInterrupted) && !task.Terminal() {
			status := taskcenter.Failed
			if job.State == ArtifactCancelled {
				status = taskcenter.Cancelled
			} else if job.State == ArtifactInterrupted {
				status = taskcenter.Interrupted
			}
			updated, transitionErr := s.Tasks.Transition(ctx, task.UserID, "admin", task.ID, status, job.SafeMessage)
			return updated, transitionErr
		}
		if actor.ID == "system" || actor.ID == "" {
			return s.markBackupInterrupted(ctx, task, job, item)
		}
		if (job.Checkpoint == CheckpointBackupArchiveReady || job.Phase == "verifying") && item.Path != "" && fileExists(item.Path) && item.Format == "zip" {
			s.auditTask(task, "backup.resume", "success", "backup verification resumed after restart")
			s.mu.Lock()
			s.activeBackup[job.ID] = struct{}{}
			s.mu.Unlock()
			finalPath := filepath.Join(filepath.Dir(item.Path), job.ArtifactID+".artifact")
			if err := s.Tasks.Run(ctx, task, func(workerCtx context.Context) error {
				return s.runBackupTask(workerCtx, actor, job, finalPath)
			}); err != nil {
				return taskcenter.Task{}, err
			}
			return task, nil
		}
		return s.markBackupInterrupted(ctx, task, job, item)
	}
	if source.Operation == "restore" {
		job, getErr := s.Repository.GetRestoreJob(ctx, source.RestoreJobID)
		if getErr != nil {
			return taskcenter.Task{}, getErr
		}
		if restoreTerminalState(job.State) {
			return s.reconcileRestoreTerminal(ctx, task, job)
		}
		if actor.ID == "system" || actor.ID == "" {
			return s.markRestoreInterrupted(ctx, task, job)
		}
		return s.markRestoreInterrupted(ctx, task, job)
	}
	// A rollback that was interrupted after it began cannot be replayed blindly.
	job, getErr := s.Repository.GetRestoreJob(ctx, source.RestoreJobID)
	if getErr != nil {
		return taskcenter.Task{}, getErr
	}
	if restoreTerminalState(job.State) {
		status := taskcenter.Failed
		message := job.SafeMessage
		if job.State == RestoreRolledBack {
			status, message = taskcenter.Success, "恢复安全回滚已完成"
		}
		return s.reconcileTaskTerminal(ctx, task, status, message)
	}
	job.State, job.Phase, job.RecoveryAction, job.ManualInterventionRequired = RestoreManualIntervention, "manual_intervention", RecoveryManualIntervention, true
	job.SafeMessage, job.Error, job.FailureCode = "回滚在系统重启期间中断，需要人工确认目标状态", "rollback interrupted", "ROLLBACK_INTERRUPTED"
	job.UpdatedAt = s.now()
	if err = s.Repository.SaveRestoreJob(ctx, job); err != nil {
		return taskcenter.Task{}, err
	}
	s.releaseRestoreLocks(ctx, job)
	updated, err := s.Tasks.Transition(ctx, task.UserID, "admin", task.ID, taskcenter.Interrupted, job.SafeMessage)
	return updated, err
}

func restoreTerminalState(state RestoreState) bool {
	switch state {
	case RestoreSucceeded, RestoreFailed, RestoreCancelled, RestoreInterrupted, RestoreRolledBack, RestoreManualIntervention:
		return true
	default:
		return false
	}
}

func (s *Service) reconcileRestoreTerminal(ctx context.Context, task taskcenter.Task, job RestoreJob) (taskcenter.Task, error) {
	s.releaseRestoreLocks(ctx, job)
	status := taskcenter.Interrupted
	message := job.SafeMessage
	switch job.State {
	case RestoreSucceeded:
		status, message = taskcenter.Success, "恢复已完成，任务状态已对齐"
	case RestoreCancelled:
		status, message = taskcenter.Cancelled, "恢复已取消，任务状态已对齐"
	case RestoreFailed, RestoreRolledBack, RestoreManualIntervention:
		status = taskcenter.Failed
		if message == "" {
			message = "恢复已结束，需要查看处理结果"
		}
	}
	return s.reconcileTaskTerminal(ctx, task, status, message)
}

func (s *Service) reconcileTaskTerminal(ctx context.Context, task taskcenter.Task, status taskcenter.Status, message string) (taskcenter.Task, error) {
	if task.Terminal() {
		return task, nil
	}
	if task.Status == taskcenter.Queued {
		started, err := s.Tasks.Transition(ctx, task.UserID, "admin", task.ID, taskcenter.Running, "恢复已对齐任务状态")
		if err != nil {
			return taskcenter.Task{}, err
		}
		task = started
	}
	return s.Tasks.Transition(ctx, task.UserID, "admin", task.ID, status, message)
}

func (s *Service) releaseRestoreLocks(ctx context.Context, job RestoreJob) {
	seen := map[string]struct{}{}
	for _, artifactID := range []string{job.ArtifactID, job.SafetyArtifactID} {
		if artifactID == "" {
			continue
		}
		if _, exists := seen[artifactID]; exists {
			continue
		}
		seen[artifactID] = struct{}{}
		artifact, err := s.Repository.GetArtifact(ctx, artifactID)
		if err != nil || !artifact.Locked {
			continue
		}
		if locker, ok := s.Repository.(artifactOwnerLocker); ok && artifact.LockOwner != "" {
			_ = locker.UnlockArtifactOwned(ctx, artifact.ID, artifact.LockOwner)
		} else if locker, ok := s.Repository.(artifactLocker); ok {
			_ = locker.UnlockArtifact(ctx, artifact.ID)
		}
	}
}

func (s *Service) markBackupInterrupted(ctx context.Context, task taskcenter.Task, job BackupJob, item Artifact) (taskcenter.Task, error) {
	if task.CancelRequested || job.State == ArtifactCancelling {
		if job.State == ArtifactSucceeded || item.State == ArtifactSucceeded || job.Checkpoint == CheckpointCompleted {
			return s.reconcileTaskTerminal(ctx, task, taskcenter.Success, "备份已完成，取消请求到达前任务已结束")
		}
		item.State, job.State, job.Phase, job.Cancellable = ArtifactCancelled, ArtifactCancelled, "cancelled", false
		job.Progress, job.FailureCode, job.FailureCategory, job.Retryable = 100, "CANCELLED", FailureTransient, true
		job.SafeMessage = "备份取消请求已在重启恢复时完成"
		if err := os.Remove(item.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
			job.CleanupWarning = "Cancelled with cleanup warning"
		}
		job.UpdatedAt = s.now()
		if err := s.Repository.SaveArtifact(ctx, item); err != nil {
			return taskcenter.Task{}, err
		}
		if err := s.Repository.SaveBackupJob(ctx, job); err != nil {
			return taskcenter.Task{}, err
		}
		if item.Locked {
			if locker, ok := s.Repository.(artifactOwnerLocker); ok && item.LockOwner != "" {
				_ = locker.UnlockArtifactOwned(ctx, item.ID, item.LockOwner)
			} else if locker, ok := s.Repository.(artifactLocker); ok {
				_ = locker.UnlockArtifact(ctx, item.ID)
			}
		}
		return s.reconcileTaskTerminal(ctx, task, taskcenter.Cancelled, job.SafeMessage)
	}
	failureStage := job.Phase
	item.State, job.State, job.Phase, job.Cancellable = ArtifactInterrupted, ArtifactInterrupted, "interrupted", false
	job.FailureStage, job.FailureCode, job.SafeMessage, job.FailureCategory, job.Retryable = failureStage, "INTERRUPTED", "任务在系统重启期间中断，临时备份已清理，可重试", FailureTransient, true
	if err := os.Remove(item.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		job.CleanupWarning = "Interrupted with cleanup warning"
	}
	job.UpdatedAt = s.now()
	if err := s.Repository.SaveArtifact(ctx, item); err != nil {
		return taskcenter.Task{}, err
	}
	if err := s.Repository.SaveBackupJob(ctx, job); err != nil {
		return taskcenter.Task{}, err
	}
	if item.Locked {
		if locker, ok := s.Repository.(artifactOwnerLocker); ok && item.LockOwner != "" {
			_ = locker.UnlockArtifactOwned(ctx, item.ID, item.LockOwner)
		} else if locker, ok := s.Repository.(artifactLocker); ok {
			_ = locker.UnlockArtifact(ctx, item.ID)
		}
	}
	s.auditTask(task, "backup.interrupted", "failed", "backup interrupted during panel restart")
	return s.Tasks.Transition(ctx, task.UserID, "admin", task.ID, taskcenter.Interrupted, job.SafeMessage)
}

func (s *Service) markRestoreInterrupted(ctx context.Context, task taskcenter.Task, job RestoreJob) (taskcenter.Task, error) {
	if task.CancelRequested || job.State == RestoreCancelling {
		failureStage := job.Phase
		job.State, job.Phase, job.Cancellable = RestoreCancelled, "cancelled", false
		job.FailureStage, job.FailureCode, job.FailureCategory = failureStage, "RESTORE_CANCELLED", FailureTransient
		job.SafeMessage, job.RecoveryAction, job.Retryable = "恢复取消请求已在重启恢复时完成", RecoveryRetry, true
		job.UpdatedAt = s.now()
		if err := s.Repository.SaveRestoreJob(ctx, job); err != nil {
			return taskcenter.Task{}, err
		}
		s.releaseRestoreLocks(ctx, job)
		return s.reconcileTaskTerminal(ctx, task, taskcenter.Cancelled, job.SafeMessage)
	}
	failureStage := job.Phase
	failure := restoreRecoveryDecision(job)
	job.State, job.Phase, job.FailureStage, job.FailureCode, job.FailureCategory = RestoreInterrupted, "interrupted", failureStage, failure.Code, failure.Category
	job.SafeMessage, job.RecoveryAction, job.Retryable = failure.SafeMessage, failure.RecoveryAction, failure.Retryable
	job.RollbackAvailable = failure.RecoveryAction == RecoveryRollback && job.SafetyArtifactID != ""
	job.ManualInterventionRequired = failure.RecoveryAction == RecoveryManualIntervention
	job.Cancellable = false
	job.UpdatedAt = s.now()
	if err := s.Repository.SaveRestoreJob(ctx, job); err != nil {
		return taskcenter.Task{}, err
	}
	s.releaseRestoreLocks(ctx, job)
	s.auditTask(task, "restore.interrupted", "failed", failure.SafeMessage)
	return s.Tasks.Transition(ctx, task.UserID, "admin", task.ID, taskcenter.Interrupted, failure.SafeMessage)
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func (s *Service) resumeBackupVerification(ctx context.Context, actor hosts.User, job BackupJob, item Artifact, finalPath string) error {
	defer s.removeActiveBackup(job.ID)
	task := taskcenter.Task{ID: job.TaskID, UserID: job.UserID, HostID: item.HostID}
	finishCancelled := func() error {
		job.State, job.Phase, job.Progress, job.Cancellable = ArtifactCancelled, "cancelled", 100, false
		job.SafeMessage, job.Error, job.UpdatedAt = "备份已取消", "", s.now()
		item.State = ArtifactCancelled
		if removeErr := os.Remove(item.Path); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			job.CleanupWarning = "Cancelled with cleanup warning"
		}
		if saveErr := s.Repository.SaveArtifact(context.Background(), item); saveErr != nil {
			return saveErr
		}
		if saveErr := s.Repository.SaveBackupJob(context.Background(), job); saveErr != nil {
			return saveErr
		}
		_, transitionErr := s.Tasks.Transition(context.Background(), actor.ID, "admin", job.TaskID, taskcenter.Cancelled, job.SafeMessage)
		return transitionErr
	}
	if job.State == ArtifactCancelling || errors.Is(ctx.Err(), context.Canceled) {
		return finishCancelled()
	}
	if !fileExists(item.Path) {
		_, err := s.markBackupInterrupted(ctx, task, job, item)
		return err
	}
	checksum, size, err := sha256FileContext(ctx, item.Path)
	if err == nil {
		err = verifyArchiveContext(ctx, item.Path, checksum)
	}
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) || job.State == ArtifactCancelling {
			return finishCancelled()
		}
		job.State, job.Phase, job.Cancellable = ArtifactInterrupted, "interrupted", false
		failure := classifyFailure(err)
		job.Error, job.FailureCode, job.SafeMessage, job.FailureCategory, job.Retryable = safeError(err), failure.Code, "备份校验在系统重启后无法完成，可重试", FailureCorruption, false
		job.FailureStage = "verifying"
		if removeErr := os.Remove(item.Path); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			job.CleanupWarning = "Interrupted with cleanup warning"
		}
		item.State = ArtifactInterrupted
		job.UpdatedAt = s.now()
		if saveErr := s.Repository.SaveArtifact(context.Background(), item); saveErr != nil {
			return saveErr
		}
		if saveErr := s.Repository.SaveBackupJob(context.Background(), job); saveErr != nil {
			return saveErr
		}
		_, transitionErr := s.Tasks.Transition(context.Background(), actor.ID, "admin", job.TaskID, taskcenter.Interrupted, job.SafeMessage)
		if transitionErr != nil {
			return transitionErr
		}
		return err
	}
	if err = ctx.Err(); err != nil {
		return finishCancelled()
	}
	if err = os.Rename(item.Path, finalPath); err != nil {
		failure := classifyFailure(err)
		job.State, job.Phase, job.Progress, job.Cancellable = ArtifactFailed, "failed", 100, false
		job.Error, job.FailureCode, job.SafeMessage, job.FailureStage, job.FailureCategory, job.Retryable = safeError(err), failure.Code, failure.SafeMessage, "finalizing", failure.Category, failure.Retryable
		item.State = ArtifactFailed
		if removeErr := os.Remove(item.Path); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			job.CleanupWarning = "Failed with cleanup warning"
		}
		job.UpdatedAt = s.now()
		if saveErr := s.Repository.SaveArtifact(context.Background(), item); saveErr != nil {
			return saveErr
		}
		if saveErr := s.Repository.SaveBackupJob(context.Background(), job); saveErr != nil {
			return saveErr
		}
		_, transitionErr := s.Tasks.Transition(context.Background(), actor.ID, "admin", job.TaskID, taskcenter.Failed, failure.SafeMessage)
		if transitionErr != nil {
			return transitionErr
		}
		return err
	}
	item.Path, item.Size, item.Checksum, item.State = finalPath, size, checksum, ArtifactSucceeded
	job.State, job.Phase, job.Progress, job.Cancellable, job.Checkpoint = ArtifactSucceeded, "completed", 100, false, CheckpointCompleted
	job.LastSuccessfulCheckpoint, job.SafeMessage, job.UpdatedAt = CheckpointCompleted, "备份完成", s.now()
	if err = s.Repository.SaveArtifact(context.Background(), item); err != nil {
		return err
	}
	if err = s.Repository.SaveBackupJob(context.Background(), job); err != nil {
		return err
	}
	return s.completeBackupTask(actor, job.TaskID, taskcenter.Success, "备份完成")
}

func (s *Service) auditTask(task taskcenter.Task, action, outcome, message string) {
	audit.RecordBestEffort(context.Background(), s.Audit, audit.Event{UserID: task.UserID, Role: "admin", Action: action, HostID: task.HostID, Target: task.ID, Outcome: outcome, Message: message})
}

func (s *Service) executeRestoreAsync(ctx context.Context, actor hosts.User, artifactID string, request RestoreRequest) (RestoreJob, taskcenter.Task, error) {
	if !actorCanWrite(actor) {
		return RestoreJob{}, taskcenter.Task{}, ErrRestoreNotAllowed
	}
	s.restoreCreateMu.Lock()
	defer s.restoreCreateMu.Unlock()
	if request.IdempotencyKey != "" {
		// Keep the durable lookup and first write atomic within the server
		// process; the repository remains the restart-safe source of truth.
		s.idempotencyMu.Lock()
		defer s.idempotencyMu.Unlock()
	}
	if request.IdempotencyKey != "" {
		if existing, findErr := s.Repository.FindRestoreJobByIdempotency(ctx, actor.ID, request.IdempotencyKey); findErr == nil {
			return existing, s.taskForRestore(ctx, actor, existing), nil
		} else if !errors.Is(findErr, ErrNotFound) {
			return RestoreJob{}, taskcenter.Task{}, findErr
		}
	}
	plan, err := s.RestorePlanWithTarget(ctx, actor, artifactID, request.TargetPath, request.TargetDatabase)
	if err != nil {
		return RestoreJob{}, taskcenter.Task{}, err
	}
	if !request.Confirm {
		return RestoreJob{}, taskcenter.Task{}, ErrConfirmation
	}
	if len(plan.Conflicts) > 0 && !request.Force {
		return RestoreJob{}, taskcenter.Task{}, ErrTargetExists
	}
	if !plan.CanExecute {
		return RestoreJob{}, taskcenter.Task{}, ErrPreflightBlocked
	}
	item, err := s.Repository.GetArtifact(ctx, artifactID)
	if err != nil {
		return RestoreJob{}, taskcenter.Task{}, err
	}
	if existing, activeErr := s.activeRestoreJob(ctx, actor.ID, artifactID); activeErr == nil {
		return existing, s.taskForRestore(ctx, actor, existing), ErrConflict
	} else if !errors.Is(activeErr, ErrNotFound) {
		return RestoreJob{}, taskcenter.Task{}, activeErr
	}
	jobID := uuid.NewString()
	now := s.now()
	attempt := request.Attempt
	if attempt < 1 {
		attempt = 1
	}
	job := RestoreJob{ID: jobID, UserID: actor.ID, ArtifactID: artifactID, PlanID: plan.ID, TargetPath: plan.TargetPath, TargetDatabase: plan.TargetDatabase, State: RestorePending, Phase: "preparing", Progress: 0, Cancellable: true, Attempt: attempt, RetryOf: request.RetryOf, Force: request.Force, IdempotencyKey: request.IdempotencyKey, CreatedAt: now, UpdatedAt: now}
	task, err := s.Tasks.Create(ctx, taskcenter.Task{UserID: actor.ID, Source: taskcenter.SourceBackup, SourceID: taskcenter.EncodeBackupSource(taskcenter.BackupSource{Operation: "restore", RestoreJobID: jobID, ArtifactID: artifactID, HostID: item.HostID, TargetPath: plan.TargetPath, TargetDatabase: plan.TargetDatabase}), HostID: item.HostID, Name: "恢复 " + item.Name})
	if err != nil {
		return RestoreJob{}, taskcenter.Task{}, err
	}
	job.TaskID = task.ID
	if err = s.Repository.SaveRestoreJob(ctx, job); err != nil {
		s.failCreatedRestore(ctx, actor, task, job, err)
		return RestoreJob{}, task, err
	}
	if request.IdempotencyKey != "" {
		s.mu.Lock()
		s.idempotency[actor.ID+":restore:"+request.IdempotencyKey] = job.ID
		s.mu.Unlock()
	}
	if err = s.Tasks.Run(ctx, task, func(workerCtx context.Context) error {
		return s.runRestoreTask(workerCtx, actor, job)
	}); err != nil {
		s.failCreatedRestore(ctx, actor, task, job, err)
		return RestoreJob{}, task, err
	}
	return job, task, nil
}

func (s *Service) failCreatedRestore(ctx context.Context, actor hosts.User, task taskcenter.Task, job RestoreJob, cause error) {
	job.State, job.Phase, job.Progress, job.Cancellable = RestoreFailed, "failed", 100, false
	job.Error, job.SafeMessage, job.FailureCode = safeError(cause), "恢复任务记录保存失败，任务已停止", "RESTORE_RECORD_PERSISTENCE_FAILED"
	job.FailureCategory, job.RecoveryAction, job.Retryable = FailureResource, RecoveryRetry, true
	job.UpdatedAt = s.now()
	_ = s.Repository.SaveRestoreJob(context.Background(), job)
	if s.Tasks != nil && task.ID != "" {
		if _, transitionErr := s.Tasks.Transition(context.Background(), actor.ID, actor.Role, task.ID, taskcenter.Failed, job.SafeMessage); transitionErr != nil {
			_ = s.Tasks.AddLog(context.Background(), actor.ID, actor.Role, task.ID, "error", job.SafeMessage)
		}
	}
}

func (s *Service) taskForRestore(ctx context.Context, actor hosts.User, job RestoreJob) taskcenter.Task {
	if s.Tasks == nil || job.TaskID == "" {
		return taskcenter.Task{}
	}
	task, err := s.Tasks.Get(ctx, actor.ID, actor.Role, job.TaskID)
	if err != nil {
		return taskcenter.Task{}
	}
	return task
}

// AuthorizeRestoreJob fails closed for legacy rows that predate persisted
// RestoreJob ownership. Their Task Center owner is the only safe fallback;
// if that task is missing, a non-admin cannot operate the restore job.
func (s *Service) AuthorizeRestoreJob(ctx context.Context, actor hosts.User, id string) (RestoreJob, error) {
	job, err := s.Repository.GetRestoreJob(ctx, id)
	if err != nil {
		return RestoreJob{}, err
	}
	artifact, artifactErr := s.Repository.GetArtifact(ctx, job.ArtifactID)
	if artifactErr != nil {
		return RestoreJob{}, artifactErr
	}
	if err := s.authorizeArtifact(actor, artifact); err != nil {
		return RestoreJob{}, err
	}
	if actor.Role == "admin" {
		return job, nil
	}
	if strings.TrimSpace(actor.ID) == "" {
		return RestoreJob{}, ErrRestoreNotAllowed
	}
	if job.UserID != "" {
		if job.UserID != actor.ID {
			return RestoreJob{}, ErrRestoreNotAllowed
		}
		return job, nil
	}
	if s.Tasks == nil || job.TaskID == "" {
		return RestoreJob{}, ErrRestoreNotAllowed
	}
	ownerTask, taskErr := s.Tasks.Get(ctx, actor.ID, "admin", job.TaskID)
	if taskErr != nil || ownerTask.UserID != actor.ID {
		return RestoreJob{}, ErrRestoreNotAllowed
	}
	job.UserID = ownerTask.UserID
	return job, nil
}

// verifyArtifactInline is a bounded restore sub-step. It intentionally does
// not create another Task Center task: the parent restore worker owns the
// complete cancellation, checkpoint and recovery lifecycle.
func (s *Service) verifyArtifactInline(ctx context.Context, actor hosts.User, id string) (Artifact, error) {
	if !actorCanRead(actor) {
		return Artifact{}, ErrRestoreNotAllowed
	}
	item, err := s.Repository.GetArtifact(ctx, id)
	if err != nil {
		return Artifact{}, err
	}
	verifyErr := verifyArtifactContext(ctx, item.Path, item.Checksum, item.Format)
	if verifyErr != nil {
		item.Verification, item.State = VerificationFailed, ArtifactFailed
		persistCtx := ctx
		if ctx.Err() != nil {
			persistCtx = context.Background()
		}
		if saveErr := s.Repository.SaveArtifact(persistCtx, item); saveErr != nil {
			return Artifact{}, errors.Join(verifyErr, saveErr)
		}
		return item, verifyErr
	}
	item.Verification, item.State = VerificationVerified, ArtifactSucceeded
	if err = s.Repository.SaveArtifact(ctx, item); err != nil {
		return Artifact{}, err
	}
	return item, nil
}

func (s *Service) activeRestoreJob(ctx context.Context, userID, artifactID string) (RestoreJob, error) {
	items, err := s.Repository.ListRestoreJobs(ctx)
	if err != nil {
		return RestoreJob{}, err
	}
	for _, item := range items {
		if item.UserID == userID && item.ArtifactID == artifactID && activeRestoreState(item.State) {
			return item, nil
		}
	}
	return RestoreJob{}, ErrNotFound
}

func (s *Service) runRestoreTask(ctx context.Context, actor hosts.User, job RestoreJob) (err error) {
	if !s.acquireRestore(job.ArtifactID) {
		return ErrConflict
	}
	defer s.releaseRestore(job.ArtifactID)
	item, err := s.Repository.GetArtifact(ctx, job.ArtifactID)
	if err != nil {
		return err
	}
	unlockItem, err := s.lockArtifactOwned(ctx, &item, "restore:"+job.TaskID)
	if err != nil {
		return err
	}
	defer unlockItem()
	if latest, getErr := s.Repository.GetRestoreJob(context.Background(), job.ID); getErr != nil {
		return getErr
	} else {
		job = latest
	}
	if len(job.PreState) == 0 {
		job.PreState = captureRestorePreState(job, item)
		if err = s.Repository.SaveRestoreJob(context.Background(), job); err != nil {
			return err
		}
	}
	defer func() {
		if err == nil {
			return
		}
		current, getErr := s.Repository.GetRestoreJob(context.Background(), job.ID)
		if getErr != nil {
			err = errors.Join(err, getErr)
		} else {
			job = current
		}
		failure := restoreFailure(err, job.State, job.SafetyArtifactID)
		job.Error, job.FailureCode, job.SafeMessage, job.FailureStage, job.FailureCategory = safeError(err), failure.Code, failure.SafeMessage, job.Phase, failure.Category
		job.Retryable, job.RecoveryAction = failure.Retryable, failure.RecoveryAction
		job.Cancellable = false
		if errors.Is(err, context.Canceled) && (canCancelRestore(job.State) || job.State == RestoreCancelling) {
			job.State, job.Phase, job.RecoveryAction, job.Retryable = RestoreCancelled, "cancelled", RecoveryRetry, true
			job.SafeMessage = "恢复已在安全边界停止"
		} else if failure.RecoveryAction == RecoveryRollback {
			job.State, job.Phase, job.RollbackAvailable = RestoreFailed, "failed", true
		} else if failure.RecoveryAction == RecoveryManualIntervention {
			job.State, job.Phase, job.ManualInterventionRequired = RestoreManualIntervention, "manual_intervention", true
		} else {
			job.State, job.Phase = RestoreFailed, "failed"
		}
		job.UpdatedAt = s.now()
		if saveErr := s.Repository.SaveRestoreJob(context.Background(), job); saveErr != nil {
			err = errors.Join(err, saveErr)
		}
		status := taskcenter.Failed
		if job.State == RestoreCancelled {
			status = taskcenter.Cancelled
		}
		if taskErr := s.completeBackupTask(actor, job.TaskID, status, failure.SafeMessage); taskErr != nil {
			err = errors.Join(err, taskErr)
		}
		s.auditTask(taskcenter.Task{ID: job.TaskID, UserID: actor.ID, HostID: item.HostID}, "restore.failure", "failed", failure.SafeMessage)
	}()
	if job.State == RestoreCancelling || errors.Is(ctx.Err(), context.Canceled) {
		return context.Canceled
	}
	if err = s.updateRestore(&job, RestorePreparing, "preparing", 5, CheckpointValidated, "校验 Artifact 与恢复目标"); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = verifyArtifactContext(ctx, item.Path, item.Checksum, item.Format); err != nil {
		return err
	}
	job.Checkpoint = CheckpointValidated
	job.LastSuccessfulCheckpoint = CheckpointValidated
	if err = s.Repository.SaveRestoreJob(context.Background(), job); err != nil {
		return err
	}
	var safety Artifact
	if item.Source.Kind == SourcePanel || item.Source.Kind == SourceDatabase || item.Source.Kind == SourceApplication || (job.Force && remoteFilesInPlace(item.Source, job.TargetPath)) {
		if err = s.updateRestore(&job, RestoreBackingUpCurrent, "safety_backup", 15, CheckpointValidated, "创建恢复前安全备份"); err != nil {
			return err
		}
		safetySource := databaseRestoreTargetSource(item.Source, job.TargetDatabase)
		safetyPlan, planErr := s.PlanBackupAs(ctx, actor, PreflightRequest{Source: safetySource, StorageID: item.StorageID})
		if planErr != nil || !safetyPlan.CanExecute {
			if planErr == nil {
				planErr = ErrPreflightBlocked
			}
			return fmt.Errorf("pre-restore safety backup plan: %w", planErr)
		}
		safety, _, err = s.createBackupSync(ctx, actor, CreateRequest{Source: safetySource, PlanID: safetyPlan.ID, StorageID: item.StorageID, Confirm: true, IdempotencyKey: "restore-safety:" + job.ID, ExpiresAt: restoreSafetyExpiry(s.now()), Metadata: map[string]string{metaRestoreSafety: job.ID}, ParentTaskID: job.TaskID})
		if err != nil {
			return fmt.Errorf("pre-restore safety backup: %w", err)
		}
		job.SafetyArtifactID = safety.ID
		if err = s.Repository.SaveRestoreJob(context.Background(), job); err != nil {
			return err
		}
		if _, err = s.verifyArtifactInline(ctx, actor, safety.ID); err != nil {
			return fmt.Errorf("pre-restore safety backup verification: %w", err)
		}
		unlockSafety, lockErr := s.lockArtifactOwned(ctx, &safety, "restore:"+job.TaskID+":safety")
		if lockErr != nil {
			return lockErr
		}
		defer unlockSafety()
		if err = s.Repository.SaveRestoreJob(context.Background(), job); err != nil {
			return err
		}
		job.Checkpoint, job.LastSuccessfulCheckpoint = CheckpointSafetyBackupCreated, CheckpointSafetyBackupCreated
		recordRestoreStep(&job, string(CheckpointSafetyBackupCreated))
		if err = s.Repository.SaveRestoreJob(context.Background(), job); err != nil {
			return err
		}
	}
	if err = s.updateRestore(&job, RestoreRestoring, "restoring", 50, CheckpointRestoreStarted, "写入恢复目标"); err != nil {
		return err
	}
	archivePath := item.Path
	if remoteFilesSource(item.Source) && item.Format == dedupFormat {
		path, cleanup, materializeErr := materializeArchive(ctx, item)
		if materializeErr != nil {
			return materializeErr
		}
		defer cleanup()
		archivePath = path
	}
	if item.Source.Kind == SourceDatabase {
		if s.DatabaseExecutor == nil {
			return ErrUnsupported
		}
		err = s.DatabaseExecutor.Restore(ctx, actor, item.Source, item.Path, job.TargetDatabase)
	} else if item.Source.Kind == SourceApplication {
		if s.ApplicationExecutor == nil {
			return ErrUnsupported
		}
		err = s.ApplicationExecutor.Restore(ctx, actor, item.Source, item.Path)
	} else if remoteFilesSource(item.Source) {
		if s.FilesExecutor == nil {
			return ErrUnsupported
		}
		err = s.FilesExecutor.Restore(ctx, actor, item.Source, archivePath, job.TargetPath)
	} else {
		err = restoreArchiveContext(ctx, item.Path, job.TargetPath, job.Force)
	}
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if item.Source.Kind == SourceDatabase {
		job.Checkpoint = CheckpointDatabaseRestored
	} else {
		job.Checkpoint = CheckpointFilesRestored
	}
	job.LastSuccessfulCheckpoint = job.Checkpoint
	recordRestoreStep(&job, string(job.Checkpoint))
	if err = s.Repository.SaveRestoreJob(context.Background(), job); err != nil {
		return err
	}
	if err = s.updateRestore(&job, RestoreVerifying, "verifying", 90, job.Checkpoint, "执行恢复后校验"); err != nil {
		return err
	}
	if item.Source.Kind == SourceDatabase {
		err = s.DatabaseExecutor.VerifyRestore(ctx, actor, item.Source, job.TargetDatabase)
	} else if item.Source.Kind == SourceApplication {
		err = s.ApplicationExecutor.VerifyRestore(ctx, actor, item.Source)
	} else if remoteFilesSource(item.Source) {
		err = s.FilesExecutor.VerifyRestore(ctx, actor, item.Source, archivePath, job.TargetPath)
	} else {
		err = verifyRestoredTarget(item.Path, job.TargetPath)
	}
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = s.restoreCancellationRequested(job); err != nil {
		return err
	}
	job.State, job.Phase, job.Progress, job.Cancellable = RestoreSucceeded, "completed", 100, false
	job.Checkpoint, job.LastSuccessfulCheckpoint = CheckpointCompleted, CheckpointCompleted
	recordRestoreStep(&job, string(CheckpointHealthVerified), string(CheckpointCompleted))
	job.RecoveryAction, job.Retryable, job.RollbackAvailable = RecoveryNone, false, false
	job.SafeMessage, job.UpdatedAt = "恢复完成", s.now()
	if err = s.saveRestoreJobIfState(context.Background(), job, RestoreVerifying); err != nil {
		return err
	}
	return s.completeBackupTask(actor, job.TaskID, taskcenter.Success, "恢复完成")
}

func (s *Service) saveRestoreJobIfState(ctx context.Context, job RestoreJob, expected RestoreState) error {
	if saver, ok := s.Repository.(restoreJobStateCompareSaver); ok {
		saved, err := saver.SaveRestoreJobIfState(ctx, job, expected)
		if err != nil {
			return err
		}
		if saved {
			return nil
		}
		latest, err := s.Repository.GetRestoreJob(context.Background(), job.ID)
		if err != nil {
			return err
		}
		if latest.State == RestoreCancelling {
			return context.Canceled
		}
		return ErrConflict
	}
	return s.Repository.SaveRestoreJob(ctx, job)
}

func (s *Service) restoreCancellationRequested(job RestoreJob) error {
	current, err := s.Repository.GetRestoreJob(context.Background(), job.ID)
	if err != nil {
		return err
	}
	if current.State == RestoreCancelling {
		return context.Canceled
	}
	if s.Tasks == nil || job.TaskID == "" {
		return nil
	}
	task, err := s.Tasks.Get(context.Background(), job.UserID, "admin", job.TaskID)
	if err != nil {
		return err
	}
	if task.CancelRequested || task.Status == taskcenter.Cancelling {
		return context.Canceled
	}
	return nil
}

func (s *Service) updateRestore(job *RestoreJob, state RestoreState, phase string, progress int, checkpoint Checkpoint, step string) error {
	if job == nil || !CanRestoreTransition(job.State, state) {
		return ErrInvalidTransition
	}
	job.State, job.Phase, job.Progress, job.Cancellable = state, phase, progress, canCancelRestore(state)
	job.CurrentStep, job.Checkpoint = step, checkpoint
	if restoreCheckpointCompleted(checkpoint) {
		job.LastSuccessfulCheckpoint = checkpoint
	}
	job.UpdatedAt = s.now()
	if err := s.Repository.SaveRestoreJob(context.Background(), *job); err != nil {
		return err
	}
	return nil
}

func captureRestorePreState(job RestoreJob, item Artifact) map[string]string {
	state := map[string]string{
		"artifactId":     item.ID,
		"sourceKind":     string(item.Source.Kind),
		"targetPath":     job.TargetPath,
		"targetDatabase": job.TargetDatabase,
		"captured":       "true",
	}
	if job.TargetPath != "" {
		info, err := os.Lstat(job.TargetPath)
		if err == nil {
			state["targetExists"] = "true"
			state["targetMode"] = info.Mode().String()
			switch {
			case info.Mode()&os.ModeSymlink != 0:
				state["targetKind"] = "symlink"
			case info.IsDir():
				state["targetKind"] = "directory"
			default:
				state["targetKind"] = "file"
			}
		} else if errors.Is(err, os.ErrNotExist) {
			state["targetExists"] = "false"
		} else {
			state["targetProbeError"] = safeError(err)
		}
	}
	if item.Source.Kind == SourceDatabase {
		state["databaseState"] = "executor-owned"
	}
	if item.Source.Kind == SourceApplication {
		state["applicationState"] = "executor-owned"
	}
	return state
}

func recordRestoreStep(job *RestoreJob, steps ...string) {
	if job == nil {
		return
	}
	for _, step := range steps {
		if step == "" {
			continue
		}
		seen := false
		for _, existing := range job.CompletedSteps {
			if existing == step {
				seen = true
				break
			}
		}
		if !seen {
			job.CompletedSteps = append(job.CompletedSteps, step)
		}
	}
}

func restoreCheckpointCompleted(checkpoint Checkpoint) bool {
	switch checkpoint {
	case CheckpointValidated, CheckpointSafetyBackupCreated, CheckpointFilesRestored, CheckpointDatabaseRestored, CheckpointConfigRestored, CheckpointTargetStarted, CheckpointHealthVerified, CheckpointCompleted, CheckpointRollbackCompleted:
		return true
	default:
		return false
	}
}

func (s *Service) RollbackRestore(ctx context.Context, actor hosts.User, restoreJobID string) (RestoreJob, taskcenter.Task, error) {
	if s.Tasks == nil {
		return RestoreJob{}, taskcenter.Task{}, ErrUnavailable
	}
	if !actorCanWrite(actor) {
		return RestoreJob{}, taskcenter.Task{}, ErrRestoreNotAllowed
	}
	s.rollbackMu.Lock()
	defer s.rollbackMu.Unlock()
	job, err := s.AuthorizeRestoreJob(ctx, actor, restoreJobID)
	if err != nil {
		return RestoreJob{}, taskcenter.Task{}, err
	}
	if job.State == RestoreRolledBack && job.RollbackTaskID == "" {
		return job, s.taskForRestore(ctx, actor, job), nil
	}
	if job.SafetyArtifactID == "" || !job.RollbackAvailable && job.State != RestoreInterrupted && job.State != RestoreFailed {
		return RestoreJob{}, taskcenter.Task{}, ErrRestoreNotAllowed
	}
	if job.RollbackTaskID != "" {
		return job, s.taskByID(ctx, actor, job.RollbackTaskID), nil
	}
	taskID := uuid.NewString()
	claimer, hasClaimer := s.Repository.(restoreRollbackClaimer)
	claimed := false
	if hasClaimer {
		claimed, err = claimer.ClaimRestoreRollback(ctx, job.ID, taskID, s.now())
		if err != nil {
			return RestoreJob{}, taskcenter.Task{}, err
		}
		if !claimed {
			latest, latestErr := s.Repository.GetRestoreJob(ctx, job.ID)
			if latestErr != nil {
				return RestoreJob{}, taskcenter.Task{}, latestErr
			}
			if latest.RollbackTaskID != "" {
				return latest, s.taskByID(ctx, actor, latest.RollbackTaskID), nil
			}
			return RestoreJob{}, taskcenter.Task{}, ErrConflict
		}
	}
	job.State, job.Phase, job.Progress, job.Cancellable = RestoreRollingBack, "rollback", 10, false
	job.RecoveryAction, job.ManualInterventionRequired = RecoveryRollback, false
	job.Checkpoint, job.CurrentStep, job.RollbackTaskID = CheckpointRollbackStarted, "恢复安全备份", taskID
	task, err := s.Tasks.Create(ctx, taskcenter.Task{ID: taskID, UserID: actor.ID, Source: taskcenter.SourceBackup, SourceID: taskcenter.EncodeBackupSource(taskcenter.BackupSource{Operation: "rollback", RestoreJobID: job.ID, ArtifactID: job.ArtifactID}), HostID: "", Name: "回滚恢复 " + job.ID})
	if err != nil {
		if claimed {
			_ = claimer.ReleaseRestoreRollback(context.Background(), job.ID, taskID)
		}
		return RestoreJob{}, taskcenter.Task{}, err
	}
	// Keep the original restore task addressable for status/cancel/retry. The
	// rollback is a separate Task Center attempt and is exposed through its
	// own RollbackTaskID.
	job.RollbackTaskID, job.UpdatedAt = task.ID, s.now()
	if err = s.Repository.SaveRestoreJob(ctx, job); err != nil {
		if _, transitionErr := s.Tasks.Transition(context.Background(), actor.ID, actor.Role, task.ID, taskcenter.Failed, "恢复回滚记录保存失败，任务已停止"); transitionErr != nil {
			_ = s.Tasks.AddLog(context.Background(), actor.ID, actor.Role, task.ID, "error", "恢复回滚记录保存失败，任务已停止")
		}
		if claimed {
			_ = claimer.ReleaseRestoreRollback(context.Background(), job.ID, taskID)
		}
		return RestoreJob{}, taskcenter.Task{}, err
	}
	if err = s.Tasks.Run(ctx, task, func(workerCtx context.Context) error { return s.runRollbackTask(workerCtx, actor, job) }); err != nil {
		job.State, job.Phase, job.ManualInterventionRequired, job.RecoveryAction = RestoreManualIntervention, "manual_intervention", true, RecoveryManualIntervention
		job.SafeMessage, job.UpdatedAt = "回滚任务无法启动，需要人工介入", s.now()
		_ = s.Repository.SaveRestoreJob(context.Background(), job)
		_, _ = s.Tasks.Transition(context.Background(), actor.ID, actor.Role, task.ID, taskcenter.Failed, job.SafeMessage)
		return RestoreJob{}, taskcenter.Task{}, err
	}
	s.auditTask(task, "restore.rollback", "success", "restore rollback started")
	return job, task, nil
}

func (s *Service) taskByID(ctx context.Context, actor hosts.User, id string) taskcenter.Task {
	if s.Tasks == nil {
		return taskcenter.Task{}
	}
	task, _ := s.Tasks.Get(ctx, actor.ID, actor.Role, id)
	return task
}

func (s *Service) runRollbackTask(ctx context.Context, actor hosts.User, job RestoreJob) (err error) {
	item, err := s.Repository.GetArtifact(ctx, job.ArtifactID)
	if err != nil {
		return err
	}
	safety, err := s.Repository.GetArtifact(ctx, job.SafetyArtifactID)
	if err != nil {
		return err
	}
	unlock, err := s.lockArtifactOwned(ctx, &safety, "rollback:"+job.RollbackTaskID)
	if err != nil {
		return err
	}
	defer unlock()
	defer func() {
		if err == nil {
			return
		}
		job.State, job.Phase, job.ManualInterventionRequired, job.RecoveryAction = RestoreManualIntervention, "manual_intervention", true, RecoveryManualIntervention
		failure := classifyFailure(err)
		job.RollbackAvailable, job.Cancellable, job.Error, job.FailureCode, job.SafeMessage = false, false, safeError(err), failure.Code, "回滚失败，需要人工介入"
		job.UpdatedAt = s.now()
		if saveErr := s.Repository.SaveRestoreJob(context.Background(), job); saveErr != nil {
			err = errors.Join(err, saveErr)
		}
		if taskErr := s.completeBackupTask(actor, job.RollbackTaskID, taskcenter.Failed, job.SafeMessage); taskErr != nil {
			err = errors.Join(err, taskErr)
		}
		s.auditTask(taskcenter.Task{ID: job.RollbackTaskID, UserID: actor.ID, HostID: item.HostID}, "restore.manual_intervention", "failed", job.SafeMessage)
	}()
	if err = verifyArtifactContext(ctx, safety.Path, safety.Checksum, safety.Format); err != nil {
		return err
	}
	if item.Source.Kind == SourceDatabase {
		if s.DatabaseExecutor == nil {
			return ErrUnsupported
		}
		err = s.DatabaseExecutor.Restore(ctx, actor, safety.Source, safety.Path, job.TargetDatabase)
		if err == nil {
			err = s.DatabaseExecutor.VerifyRestore(ctx, actor, safety.Source, job.TargetDatabase)
		}
	} else if item.Source.Kind == SourceApplication {
		if s.ApplicationExecutor == nil {
			return ErrUnsupported
		}
		err = s.ApplicationExecutor.Restore(ctx, actor, safety.Source, safety.Path)
		if err == nil {
			err = s.ApplicationExecutor.VerifyRestore(ctx, actor, safety.Source)
		}
	} else if remoteFilesSource(item.Source) {
		if s.FilesExecutor == nil {
			return ErrUnsupported
		}
		err = s.FilesExecutor.Restore(ctx, actor, safety.Source, safety.Path, job.TargetPath)
		if err == nil {
			err = s.FilesExecutor.VerifyRestore(ctx, actor, safety.Source, safety.Path, job.TargetPath)
		}
	} else {
		err = restoreArchiveContext(ctx, safety.Path, job.TargetPath, true)
		if err == nil {
			err = verifyRestoredTarget(safety.Path, job.TargetPath)
		}
	}
	if err != nil {
		return err
	}
	job.State, job.Phase, job.Progress, job.Cancellable = RestoreRolledBack, "rolled_back", 100, false
	job.Checkpoint, job.LastSuccessfulCheckpoint, job.RecoveryAction, job.RollbackAvailable = CheckpointRollbackCompleted, CheckpointRollbackCompleted, RecoveryNone, false
	job.SafeMessage, job.UpdatedAt = "已完成恢复安全回滚", s.now()
	if err = s.Repository.SaveRestoreJob(context.Background(), job); err != nil {
		return err
	}
	return s.completeBackupTask(actor, job.RollbackTaskID, taskcenter.Success, "恢复安全回滚完成")
}
