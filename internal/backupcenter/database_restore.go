package backupcenter

import (
	"context"
	"errors"
	"fmt"
	"time"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/google/uuid"
)

// executeDatabaseRestore owns the database-specific half of the restore
// state machine.  The executor is deliberately typed: it receives the
// authenticated actor and validated source, never a browser-provided command.
func (s *Service) executeDatabaseRestore(ctx context.Context, actor hosts.User, item Artifact, plan RestorePlan, request RestoreRequest) (job RestoreJob, task taskcenter.Task, err error) {
	if s.DatabaseExecutor == nil {
		return RestoreJob{}, taskcenter.Task{}, ErrUnsupported
	}
	if item.Verification != VerificationVerified {
		return RestoreJob{}, taskcenter.Task{}, ErrPreflightBlocked
	}
	if !s.acquireRestore(item.ID) {
		return RestoreJob{}, taskcenter.Task{}, ErrConflict
	}
	defer s.releaseRestore(item.ID)

	unlockItem, lockErr := s.lockArtifact(ctx, &item)
	if lockErr != nil {
		return RestoreJob{}, taskcenter.Task{}, lockErr
	}
	defer unlockItem()

	task, err = s.beginTask(ctx, actor, "恢复 "+item.Name, taskcenter.EncodeBackupSource(taskcenter.BackupSource{
		Operation: "restore", ArtifactID: item.ID, HostID: item.HostID, TargetDatabase: plan.TargetDatabase,
	}))
	if err != nil {
		return RestoreJob{}, taskcenter.Task{}, err
	}
	now := s.now()
	job = RestoreJob{
		ID: uuid.NewString(), ArtifactID: item.ID, TaskID: task.ID, PlanID: plan.ID,
		TargetDatabase: plan.TargetDatabase, State: RestorePreparing, Progress: 5,
		Cancellable: false, CreatedAt: now, UpdatedAt: now,
	}
	if err = s.Repository.SaveRestoreJob(ctx, job); err != nil {
		return job, task, err
	}
	defer func() {
		if err == nil {
			job.State = RestoreSucceeded
			job.Progress = 100
		} else if job.SafetyArtifactID != "" {
			job.State = RestoreRollingBack
			job.Progress = 95
			job.Error = safeError(err)
			job.UpdatedAt = s.now()
			rollbackCtx, rollbackCancel := context.WithTimeout(context.Background(), 15*time.Minute)
			defer rollbackCancel()
			_ = s.Repository.SaveRestoreJob(rollbackCtx, job)

			safety, safetyErr := s.Repository.GetArtifact(rollbackCtx, job.SafetyArtifactID)
			if safetyErr == nil {
				safetyErr = verifyArtifactFile(safety)
			}
			if safetyErr == nil {
				safetyErr = s.DatabaseExecutor.Restore(rollbackCtx, actor, safety.Source, safety.Path, plan.TargetDatabase)
			}
			if safetyErr == nil {
				safetyErr = s.DatabaseExecutor.VerifyRestore(rollbackCtx, actor, safety.Source, plan.TargetDatabase)
			}
			if safetyErr == nil {
				job.State = RestoreRolledBack
				job.Progress = 100
			} else {
				job.State, job.Phase = RestoreManualIntervention, "manual_intervention"
				job.RecoveryAction, job.ManualInterventionRequired, job.RollbackAvailable = RecoveryManualIntervention, true, false
				job.Error = safeError(fmt.Errorf("%v; rollback: %w", err, safetyErr))
				job.Progress = 0
			}
		} else {
			failure := restoreFailure(err, job.State, "")
			job.State, job.Phase = RestoreFailed, "failed"
			job.RecoveryAction, job.Retryable = failure.RecoveryAction, failure.Retryable
			job.FailureCode, job.FailureCategory, job.SafeMessage = failure.Code, failure.Category, failure.SafeMessage
			job.Error = safeError(err)
			job.Progress = 0
		}
		job.UpdatedAt = s.now()
		if saveErr := s.Repository.SaveRestoreJob(context.Background(), job); saveErr != nil {
			err = errors.Join(err, saveErr)
		}
		if task.ID != "" && s.Tasks != nil {
			var transitionErr error
			if job.State == RestoreSucceeded {
				_, transitionErr = s.Tasks.Transition(context.Background(), actor.ID, actor.Role, task.ID, taskcenter.Success, "恢复完成")
			} else if job.State == RestoreRolledBack {
				_, transitionErr = s.Tasks.Transition(context.Background(), actor.ID, actor.Role, task.ID, taskcenter.Failed, "恢复失败，已回滚到原状态")
			} else {
				_, transitionErr = s.Tasks.Transition(context.Background(), actor.ID, actor.Role, task.ID, taskcenter.Failed, job.Error)
			}
			if transitionErr != nil {
				err = errors.Join(err, transitionErr)
			}
		}
	}()

	job.State = RestoreBackingUpCurrent
	job.Progress = 10
	job.UpdatedAt = s.now()
	if err = s.Repository.SaveRestoreJob(ctx, job); err != nil {
		return job, task, err
	}
	safetySource := databaseRestoreTargetSource(item.Source, plan.TargetDatabase)
	safetyPlan, safetyPlanErr := s.PlanBackupAs(ctx, actor, PreflightRequest{Source: safetySource, StorageID: item.StorageID})
	if safetyPlanErr != nil || !safetyPlan.CanExecute {
		if safetyPlanErr == nil {
			safetyPlanErr = ErrPreflightBlocked
		}
		return job, task, fmt.Errorf("pre-restore safety backup plan: %w", safetyPlanErr)
	}
	safety, _, safetyErr := s.CreateBackup(ctx, actor, CreateRequest{
		Source: safetySource, PlanID: safetyPlan.ID, StorageID: item.StorageID,
		Confirm: true, IdempotencyKey: "restore-safety:" + job.ID, ExpiresAt: restoreSafetyExpiry(s.now()), Metadata: map[string]string{metaRestoreSafety: job.ID},
	})
	if safetyErr != nil {
		return job, task, fmt.Errorf("pre-restore safety backup: %w", safetyErr)
	}
	if _, err = s.verifyArtifactInline(ctx, actor, safety.ID); err != nil {
		return job, task, fmt.Errorf("pre-restore safety backup verification: %w", err)
	}
	job.SafetyArtifactID = safety.ID
	unlockSafety, lockErr := s.lockArtifact(ctx, &safety)
	if lockErr != nil {
		return job, task, lockErr
	}
	defer unlockSafety()

	job.State = RestoreRestoring
	job.Progress = 50
	job.UpdatedAt = s.now()
	if err = s.Repository.SaveRestoreJob(ctx, job); err != nil {
		return job, task, err
	}
	if err = s.DatabaseExecutor.Restore(ctx, actor, item.Source, item.Path, plan.TargetDatabase); err != nil {
		return job, task, err
	}
	job.State = RestoreVerifying
	job.Progress = 90
	job.UpdatedAt = s.now()
	if err = s.Repository.SaveRestoreJob(ctx, job); err != nil {
		return job, task, err
	}
	if err = s.DatabaseExecutor.VerifyRestore(ctx, actor, item.Source, plan.TargetDatabase); err != nil {
		return job, task, err
	}
	if request.IdempotencyKey != "" {
		key := actor.ID + ":restore:" + strings.TrimSpace(request.IdempotencyKey)
		s.mu.Lock()
		s.idempotency[key] = job.ID
		s.mu.Unlock()
	}
	return job, task, nil
}

func verifyArtifactFile(item Artifact) error {
	actual, size, err := sha256File(item.Path)
	if err != nil {
		return err
	}
	if size <= 0 || !strings.EqualFold(actual, item.Checksum) {
		return ErrChecksum
	}
	return nil
}

// Safety backups must preserve the database about to be overwritten, rather
// than the database from which the original artifact was captured.
func databaseRestoreTargetSource(source Source, target string) Source {
	if source.Kind == SourceDatabase {
		source.Database = target
	}
	return source
}
