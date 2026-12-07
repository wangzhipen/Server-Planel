// Verifying a backup and restoring it, with the locks that keep two restores apart.

package backupcenter

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/google/uuid"
)

func verifyArtifactContext(ctx context.Context, path, checksum, format string) error {
	if format == dedupFormat {
		return verifyDedupContext(ctx, path, checksum)
	}
	actual, _, err := sha256FileContext(ctx, path)
	if err != nil {
		return err
	}
	if !strings.EqualFold(actual, checksum) {
		return ErrChecksum
	}
	if strings.EqualFold(strings.TrimSpace(format), "zip") {
		return verifyArchiveContext(ctx, path, checksum)
	}
	if strings.EqualFold(strings.TrimSpace(format), "tar.gz") {
		return verifyTarGzContext(ctx, path)
	}
	return nil
}

func (s *Service) VerifyArtifact(ctx context.Context, actor hosts.User, id string) (Artifact, Verification, error) {
	item, verification, _, err := s.VerifyArtifactWithTask(ctx, actor, id)
	return item, verification, err
}

func (s *Service) VerifyArtifactWithTask(ctx context.Context, actor hosts.User, id string) (item Artifact, verification Verification, task taskcenter.Task, err error) {
	if !actorCanRead(actor) {
		return Artifact{}, Verification{}, taskcenter.Task{}, ErrRestoreNotAllowed
	}
	item, err = s.Repository.GetArtifact(ctx, id)
	if err != nil {
		return Artifact{}, Verification{}, taskcenter.Task{}, err
	}
	if err = s.authorizeArtifact(actor, item); err != nil {
		return Artifact{}, Verification{}, taskcenter.Task{}, err
	}
	verification = Verification{ID: uuid.NewString(), ArtifactID: id, State: VerificationVerifying}
	task, err = s.beginTask(ctx, actor, "校验 "+item.Name, taskcenter.EncodeBackupSource(taskcenter.BackupSource{Operation: "verify", ArtifactID: id}))
	if err != nil {
		return Artifact{}, Verification{}, taskcenter.Task{}, err
	}
	if task.ID != "" {
		defer s.finishTask(ctx, actor, task, &err)
	}
	verifyErr := verifyArtifactContext(ctx, item.Path, item.Checksum, item.Format)
	if verifyErr != nil {
		verification.State = VerificationFailed
		verification.Error = safeError(verifyErr)
		item.Verification = VerificationFailed
		item.State = ArtifactFailed
		if saveErr := s.Repository.SaveArtifact(ctx, item); saveErr != nil {
			err = saveErr
		} else {
			err = verifyErr
		}
		return item, verification, task, err
	}
	now := s.now()
	verification.State = VerificationVerified
	verification.Checksum = item.Checksum
	verification.VerifiedAt = &now
	item.Verification = VerificationVerified
	item.State = ArtifactSucceeded
	if err := s.Repository.SaveArtifact(ctx, item); err != nil {
		return Artifact{}, Verification{}, task, err
	}
	return item, verification, task, nil
}

func (s *Service) RestorePlan(ctx context.Context, actor hosts.User, artifactID, targetPath string) (RestorePlan, error) {
	return s.RestorePlanWithTarget(ctx, actor, artifactID, targetPath, "")
}

func (s *Service) RestorePlanWithTarget(ctx context.Context, actor hosts.User, artifactID, targetPath, targetDatabase string) (RestorePlan, error) {
	if !actorCanRead(actor) {
		return RestorePlan{}, ErrRestoreNotAllowed
	}
	item, err := s.Repository.GetArtifact(ctx, artifactID)
	if err != nil {
		return RestorePlan{}, err
	}
	if err := s.authorizeArtifact(actor, item); err != nil {
		return RestorePlan{}, err
	}
	if remoteFilesSource(item.Source) {
		return s.remoteFilesRestorePlan(ctx, actor, artifactID, item, targetPath), nil
	}
	if item.Source.Kind == SourceDatabase {
		targetDatabase = strings.TrimSpace(targetDatabase)
		if targetDatabase == "" {
			targetDatabase = strings.TrimSpace(item.Source.Database)
		}
		if !validDatabaseIdentifier(targetDatabase) {
			return RestorePlan{}, ErrInvalid
		}
		plan := RestorePlan{ID: uuid.NewString(), ArtifactID: artifactID, TargetDatabase: targetDatabase, SourceKind: item.Source.Kind, Steps: []string{"校验数据库 Dump SHA256", "创建恢复前安全备份", "导入目标数据库并执行恢复后连接校验"}, Conflicts: []string{}, Warnings: []string{}, RequiresConfirm: true, RequiresSafetyBackup: true, Cancellable: false, CanExecute: s.DatabaseExecutor != nil}
		if s.DatabaseExecutor == nil {
			plan.Warnings = append(plan.Warnings, "数据库恢复执行器未配置")
		}
		if item.Verification != VerificationVerified {
			plan.Warnings = append(plan.Warnings, "Artifact 尚未完成完整性校验")
			plan.CanExecute = false
		}
		if plan.CanExecute {
			if _, probeErr := s.DatabaseExecutor.Preflight(ctx, actor, databaseRestoreTargetSource(item.Source, targetDatabase)); probeErr != nil {
				plan.Warnings = append(plan.Warnings, "目标数据库连接或执行器预检未通过: "+safeError(probeErr))
				plan.CanExecute = false
			}
		}
		return plan, nil
	}
	if item.Source.Kind == SourceApplication {
		if strings.TrimSpace(item.Source.ApplicationInstanceID) == "" {
			return RestorePlan{}, ErrInvalid
		}
		plan := RestorePlan{ID: uuid.NewString(), ArtifactID: artifactID, SourceKind: item.Source.Kind, Steps: []string{"校验应用 Artifact SHA256 与 manifest", "创建恢复前应用安全备份", "恢复配置与持久化卷并执行应用健康检查"}, Conflicts: []string{}, Warnings: []string{}, RequiresConfirm: true, RequiresSafetyBackup: true, Cancellable: false, CanExecute: s.ApplicationExecutor != nil}
		if s.ApplicationExecutor == nil {
			plan.Warnings = append(plan.Warnings, "应用实例执行器未配置")
		}
		if item.Verification != VerificationVerified {
			plan.Warnings = append(plan.Warnings, "Artifact 尚未完成完整性校验")
			plan.CanExecute = false
		}
		if plan.CanExecute {
			if _, probeErr := s.ApplicationExecutor.Preflight(ctx, actor, item.Source); probeErr != nil {
				plan.Warnings = append(plan.Warnings, "应用实例或持久化数据预检未通过: "+safeError(probeErr))
				plan.CanExecute = false
			}
		}
		return plan, nil
	}
	target, err := canonicalRestorePath(targetPath, s.AllowedRoots)
	if err != nil {
		return RestorePlan{}, err
	}
	plan := RestorePlan{ID: uuid.NewString(), ArtifactID: artifactID, TargetPath: target, SourceKind: item.Source.Kind, Steps: []string{"校验 Artifact SHA256 与 manifest", "检查目标路径与覆盖冲突", "安全解压并执行恢复后校验"}, Conflicts: []string{}, Warnings: []string{}, RequiresConfirm: true, Cancellable: false, CanExecute: true}
	if _, statErr := os.Stat(target); statErr == nil {
		plan.Conflicts = append(plan.Conflicts, "目标路径已存在，默认不覆盖")
		plan.CanExecute = false
	}
	if item.Source.Kind == SourcePanel {
		plan.RequiresSafetyBackup = true
		plan.Warnings = append(plan.Warnings, "执行前后端会自动创建当前状态安全备份；在线覆盖不是默认路径")
	}
	if item.Verification != VerificationVerified {
		plan.Warnings = append(plan.Warnings, "Artifact 尚未完成完整性校验")
		plan.CanExecute = false
	}
	return plan, nil
}

func (s *Service) ExecuteRestore(ctx context.Context, actor hosts.User, artifactID string, request RestoreRequest) (job RestoreJob, task taskcenter.Task, err error) {
	if s.Tasks != nil {
		return s.executeRestoreAsync(ctx, actor, artifactID, request)
	}
	return s.executeRestoreSync(ctx, actor, artifactID, request)
}

func (s *Service) executeRestoreSync(ctx context.Context, actor hosts.User, artifactID string, request RestoreRequest) (job RestoreJob, task taskcenter.Task, err error) {
	if !actorCanWrite(actor) {
		return RestoreJob{}, taskcenter.Task{}, ErrRestoreNotAllowed
	}
	if request.IdempotencyKey != "" {
		key := actor.ID + ":restore:" + request.IdempotencyKey
		s.mu.Lock()
		existing := s.idempotency[key]
		s.mu.Unlock()
		if existing != "" {
			job, getErr := s.Repository.GetRestoreJob(ctx, existing)
			if getErr == nil {
				return job, taskcenter.Task{}, nil
			}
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
	item, err := s.Repository.GetArtifact(ctx, artifactID)
	if err != nil {
		return RestoreJob{}, taskcenter.Task{}, err
	}
	if err = s.authorizeArtifact(actor, item); err != nil {
		return RestoreJob{}, taskcenter.Task{}, err
	}
	if !plan.CanExecute {
		return RestoreJob{}, taskcenter.Task{}, ErrPreflightBlocked
	}
	if item.Source.Kind == SourceDatabase {
		return s.executeDatabaseRestore(ctx, actor, item, plan, request)
	}
	if item.Source.Kind == SourceApplication {
		return s.executeApplicationRestore(ctx, actor, item, plan, request)
	}
	if err = verifyArchive(item.Path, item.Checksum); err != nil {
		return RestoreJob{}, taskcenter.Task{}, err
	}
	if !s.acquireRestore(artifactID) {
		return RestoreJob{}, taskcenter.Task{}, ErrConflict
	}
	defer s.releaseRestore(artifactID)
	unlockItem, lockErr := s.lockArtifact(ctx, &item)
	if lockErr != nil {
		return RestoreJob{}, taskcenter.Task{}, lockErr
	}
	defer unlockItem()
	task, err = s.beginTask(ctx, actor, "恢复 "+item.Name, taskcenter.EncodeBackupSource(taskcenter.BackupSource{Operation: "restore", ArtifactID: artifactID, TargetPath: plan.TargetPath}), request.ParentTaskID)
	if err != nil {
		return RestoreJob{}, taskcenter.Task{}, err
	}
	now := s.now()
	job = RestoreJob{ID: uuid.NewString(), ArtifactID: artifactID, TaskID: task.ID, PlanID: plan.ID, TargetPath: plan.TargetPath, State: RestoreRestoring, Progress: 50, Cancellable: false, CreatedAt: now, UpdatedAt: now}
	if err = s.Repository.SaveRestoreJob(ctx, job); err != nil {
		return job, task, err
	}
	defer func() {
		if err != nil {
			if job.SafetyArtifactID != "" {
				job.State = RestoreRollingBack
				job.Progress = 95
				job.UpdatedAt = s.now()
				_ = s.Repository.SaveRestoreJob(ctx, job)
				safety, safetyErr := s.Repository.GetArtifact(ctx, job.SafetyArtifactID)
				if safetyErr == nil {
					safetyErr = verifyArchive(safety.Path, safety.Checksum)
					if safetyErr == nil {
						safetyErr = restoreArchive(safety.Path, job.TargetPath, true)
					}
				}
				if safetyErr == nil {
					job.State = RestoreRolledBack
					job.Error = safeError(err)
					job.Progress = 100
				} else {
					job.State = RestoreFailed
					job.Error = safeError(fmt.Errorf("%v; rollback: %w", err, safetyErr))
					job.Progress = 0
				}
			} else {
				job.State = RestoreFailed
				job.Error = safeError(err)
				job.Progress = 0
			}
		} else {
			job.State = RestoreSucceeded
			job.Progress = 100
		}
		job.UpdatedAt = s.now()
		_ = s.Repository.SaveRestoreJob(ctx, job)
		if task.ID != "" && s.Tasks != nil {
			if err != nil {
				_, _ = s.Tasks.Transition(ctx, actor.ID, actor.Role, task.ID, taskcenter.Failed, job.Error)
			} else {
				_, _ = s.Tasks.Transition(ctx, actor.ID, actor.Role, task.ID, taskcenter.Success, "恢复完成")
			}
		}
	}()
	if plan.RequiresSafetyBackup {
		job.State = RestoreBackingUpCurrent
		job.Progress = 10
		job.UpdatedAt = s.now()
		if err = s.Repository.SaveRestoreJob(ctx, job); err != nil {
			return job, task, err
		}
		safetyPlan, safetyPlanErr := s.PlanBackupAs(ctx, actor, PreflightRequest{Source: item.Source, StorageID: item.StorageID})
		if safetyPlanErr != nil || !safetyPlan.CanExecute {
			if safetyPlanErr == nil {
				safetyPlanErr = ErrPreflightBlocked
			}
			return job, task, fmt.Errorf("pre-restore safety backup plan: %w", safetyPlanErr)
		}
		safety, safetyTask, safetyErr := s.CreateBackup(ctx, actor, CreateRequest{Source: item.Source, PlanID: safetyPlan.ID, StorageID: item.StorageID, Confirm: true, IdempotencyKey: "restore-safety:" + job.ID, ExpiresAt: restoreSafetyExpiry(s.now()), Metadata: map[string]string{metaRestoreSafety: job.ID}})
		_ = safetyTask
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
	}
	if remoteFilesSource(item.Source) {
		err = s.FilesExecutor.Restore(ctx, actor, item.Source, item.Path, plan.TargetPath)
	} else {
		err = restoreArchiveContext(ctx, item.Path, plan.TargetPath, request.Force)
	}
	if err != nil {
		return job, task, err
	}
	if err = ctx.Err(); err != nil {
		return job, task, err
	}
	if remoteFilesSource(item.Source) {
		err = s.FilesExecutor.VerifyRestore(ctx, actor, item.Source, item.Path, plan.TargetPath)
	} else {
		err = verifyRestoredTarget(item.Path, plan.TargetPath)
	}
	if err != nil {
		return job, task, err
	}
	job.State = RestoreVerifying
	job.Progress = 90
	job.UpdatedAt = s.now()
	if err = s.Repository.SaveRestoreJob(ctx, job); err != nil {
		return job, task, err
	}
	if request.IdempotencyKey != "" {
		key := actor.ID + ":restore:" + request.IdempotencyKey
		s.mu.Lock()
		s.idempotency[key] = job.ID
		s.mu.Unlock()
	}
	return job, task, nil
}

func (s *Service) acquireRestore(artifactID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.activeRestore[artifactID]; exists {
		return false
	}
	s.activeRestore[artifactID] = struct{}{}
	return true
}

func (s *Service) releaseRestore(artifactID string) {
	s.mu.Lock()
	delete(s.activeRestore, artifactID)
	s.mu.Unlock()
}

func (s *Service) lockArtifact(ctx context.Context, item *Artifact) (func(), error) {
	owner := ""
	if item != nil {
		owner = "artifact:" + item.ID
	}
	return s.lockArtifactOwned(ctx, item, owner)
}

func (s *Service) lockArtifactOwned(ctx context.Context, item *Artifact, owner string) (func(), error) {
	if item == nil || item.ID == "" {
		return func() {}, ErrInvalid
	}
	if strings.TrimSpace(owner) == "" {
		owner = "artifact:" + item.ID
	}
	if locker, ok := s.Repository.(artifactOwnerLocker); ok {
		locked, err := locker.TryLockArtifactOwned(ctx, item.ID, owner)
		if err != nil {
			return func() {}, err
		}
		if !locked {
			return func() {}, ErrArtifactLocked
		}
		item.Locked, item.LockOwner = true, owner
		acquired := s.now()
		item.LockAcquiredAt = &acquired
		return func() { _ = locker.UnlockArtifactOwned(context.Background(), item.ID, owner) }, nil
	}
	if locker, ok := s.Repository.(artifactLocker); ok {
		locked, err := locker.TryLockArtifact(ctx, item.ID)
		if err != nil {
			return func() {}, err
		}
		if !locked {
			return func() {}, ErrArtifactLocked
		}
		item.Locked, item.LockOwner = true, owner
		acquired := s.now()
		item.LockAcquiredAt = &acquired
		return func() { _ = locker.UnlockArtifact(context.Background(), item.ID) }, nil
	}
	item.Locked, item.LockOwner = true, owner
	acquired := s.now()
	item.LockAcquiredAt = &acquired
	if err := s.Repository.SaveArtifact(ctx, *item); err != nil {
		return func() {}, err
	}
	return func() {
		item.Locked, item.LockOwner, item.LockAcquiredAt = false, "", nil
		_ = s.Repository.SaveArtifact(context.Background(), *item)
	}, nil
}

func (s *Service) GetRestoreJob(ctx context.Context, id string) (RestoreJob, error) {
	return s.Repository.GetRestoreJob(ctx, id)
}
