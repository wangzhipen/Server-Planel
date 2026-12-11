// Taking a backup: the check and plan before it, the job, and its task.

package backupcenter

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/google/uuid"
)

// Preflight keeps the original public seam for callers that only validate
// local/file sources.  Remote database probing must use PreflightAs so the
// executor receives the authenticated actor rather than a fabricated user.
func (s *Service) Preflight(ctx context.Context, request PreflightRequest) (PreflightStatus, []map[string]string, error) {
	// This non-actor seam is retained for trusted in-process schedulers and
	// tests. HTTP V8 callers always use PreflightAs with the authenticated user.
	return s.preflight(ctx, hosts.User{ID: "system", Role: "admin"}, request)
}

func (s *Service) PreflightAs(ctx context.Context, actor hosts.User, request PreflightRequest) (PreflightStatus, []map[string]string, error) {
	return s.preflight(ctx, actor, request)
}

func (s *Service) preflight(ctx context.Context, actor hosts.User, request PreflightRequest) (PreflightStatus, []map[string]string, error) {
	if s == nil || s.Repository == nil {
		return PreflightBlocked, nil, ErrUnavailable
	}
	if err := s.authorizeSource(actor, request.Source); err != nil {
		return PreflightBlocked, []map[string]string{{"key": "authorization", "status": "BLOCKED", "detail": "当前用户没有该备份源的主机权限"}}, err
	}
	if err := request.Source.Validate(); err != nil {
		return PreflightBlocked, []map[string]string{{"key": "source", "status": "BLOCKED", "detail": "备份源参数不完整"}}, err
	}
	storage, err := s.storage(ctx, request.StorageID)
	if err != nil {
		return PreflightBlocked, []map[string]string{{"key": "storage", "status": "BLOCKED", "detail": "存储不可用"}}, err
	}
	checks := []map[string]string{}
	status := PreflightPass
	add := func(key, state, detail string) {
		checks = append(checks, map[string]string{"key": key, "status": state, "detail": detail})
		if state == string(PreflightBlocked) {
			status = PreflightBlocked
		}
		if state == string(PreflightWarning) && status == PreflightPass {
			status = PreflightWarning
		}
	}
	add("storage", "PASS", "本地存储可用")
	if !storage.Writable {
		add("storage-writable", "BLOCKED", "存储目录不可写")
	} else {
		if err := os.MkdirAll(storage.Root, 0700); err != nil {
			add("storage-writable", "BLOCKED", "存储目录不可创建")
		} else {
			add("storage-writable", "PASS", "存储目录可写")
		}
	}
	if remoteFilesSource(request.Source) {
		if s.FilesExecutor == nil {
			add("source-path", "BLOCKED", "远程目录备份执行器未配置")
		} else if details, probeErr := s.FilesExecutor.Preflight(ctx, actor, request.Source); probeErr != nil {
			add("source-path", "BLOCKED", remoteFilesError(probeErr))
		} else {
			add("source-path", "PASS", details["detail"])
		}
	} else if request.Source.Kind == SourcePanel || request.Source.Kind == SourceFiles {
		if _, err := canonicalExistingPath(request.Source.Path, s.AllowedRoots); err != nil {
			add("source-path", "BLOCKED", "源路径不存在或超出允许根目录")
		} else {
			add("source-path", "PASS", "源路径通过规范化校验")
		}
	} else if request.Source.Kind == SourceDatabase {
		if s.DatabaseExecutor == nil {
			add("database-executor", "BLOCKED", "数据库备份执行器未配置")
		} else if details, probeErr := s.DatabaseExecutor.Preflight(ctx, actor, request.Source); probeErr != nil {
			add("database-executor", "BLOCKED", safeError(probeErr))
		} else {
			add("database-executor", "PASS", details["detail"])
		}
	} else if request.Source.Kind == SourceApplication {
		if s.ApplicationExecutor == nil {
			add("application-executor", "BLOCKED", "应用实例执行器未配置")
		} else if details, probeErr := s.ApplicationExecutor.Preflight(ctx, actor, request.Source); probeErr != nil {
			add("application-executor", "BLOCKED", safeError(probeErr))
		} else {
			add("application-executor", "PASS", details["detail"])
		}
	}
	if free, known := storageFreeBytes(storage.Root); known {
		if free < backupReserve {
			add("disk-free", "BLOCKED", "备份存储剩余空间不足 512 MB，备份会写满磁盘")
		} else if free < 2*backupReserve {
			add("disk-free", "WARNING", "备份存储剩余空间低于 1 GB，较大的备份可能中途停止")
		} else {
			add("disk-free", "PASS", "备份存储剩余空间可读取")
		}
	} else {
		add("disk-free", "WARNING", "当前平台无法可靠读取可用空间，执行中仍可能因磁盘不足失败")
	}
	return status, checks, nil
}

// PlanBackup performs the server-side planning stage.  The plan is
// informational and short-lived: execution never trusts a plan or a browser
// boolean as proof that a safety check passed.
func (s *Service) PlanBackup(ctx context.Context, request PreflightRequest) (BackupPlan, error) {
	// Trusted in-process callers use the actor-aware PlanBackupAs seam at the
	// HTTP boundary. Keep this compatibility seam administrator-scoped.
	return s.planBackup(ctx, hosts.User{ID: "system", Role: "admin"}, request)
}

func (s *Service) PlanBackupAs(ctx context.Context, actor hosts.User, request PreflightRequest) (BackupPlan, error) {
	return s.planBackup(ctx, actor, request)
}

func (s *Service) planBackup(ctx context.Context, actor hosts.User, request PreflightRequest) (BackupPlan, error) {
	plan := BackupPlan{
		ID: uuid.NewString(), Source: request.Source, StorageID: request.StorageID,
		Steps:    []string{"校验备份源与存储", "生成带 manifest 与 SHA-256 的 Artifact", "进入共享 Task Center 并完成状态收敛"},
		Warnings: []string{}, RequiresConfirm: true, Cancellable: false, CreatedAt: s.now(),
	}
	status, checks, err := s.preflight(ctx, actor, request)
	plan.Status, plan.Checks = status, checks
	if request.Source.Kind == SourceDatabase && s.DatabaseExecutor == nil {
		plan.Status = PreflightBlocked
		plan.Warnings = append(plan.Warnings, "数据库备份执行器未配置，不能创建可恢复 Artifact")
	}
	if request.Source.Kind == SourceApplication && s.ApplicationExecutor == nil {
		plan.Status = PreflightBlocked
		plan.Warnings = append(plan.Warnings, "应用实例执行器未配置，不能创建可恢复 Artifact")
	}
	if err != nil {
		plan.Status = PreflightBlocked
		return plan, err
	}
	plan.CanExecute = plan.Status != PreflightBlocked
	s.mu.Lock()
	for id, stored := range s.plans {
		if s.now().Sub(stored.CreatedAt) > backupPlanTTL {
			delete(s.plans, id)
		}
	}
	s.plans[plan.ID] = plan
	s.mu.Unlock()
	return plan, nil
}

func (s *Service) consumePlan(id string, source Source, storageID string) (BackupPlan, error) {
	if strings.TrimSpace(id) == "" {
		return BackupPlan{}, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	plan, ok := s.plans[id]
	if !ok || s.now().Sub(plan.CreatedAt) > backupPlanTTL {
		if ok {
			delete(s.plans, id)
		}
		return BackupPlan{}, ErrPreflightBlocked
	}
	if !reflect.DeepEqual(plan.Source, source) || strings.TrimSpace(plan.StorageID) != strings.TrimSpace(storageID) {
		return BackupPlan{}, ErrConflict
	}
	delete(s.plans, id)
	return plan, nil
}

func (s *Service) CreateBackup(ctx context.Context, actor hosts.User, request CreateRequest) (Artifact, taskcenter.Task, error) {
	if s.Tasks != nil {
		return s.createBackupAsync(ctx, actor, request)
	}
	return s.createBackupSync(ctx, actor, request)
}

// createBackupSync is retained for fixture-only callers and for the safety
// backup nested inside a restore. Production requests use Task Center's
// durable background execution path above.
func (s *Service) createBackupSync(ctx context.Context, actor hosts.User, request CreateRequest) (Artifact, taskcenter.Task, error) {
	if s == nil || s.Repository == nil {
		return Artifact{}, taskcenter.Task{}, ErrUnavailable
	}
	if !actorCanWrite(actor) {
		return Artifact{}, taskcenter.Task{}, ErrRestoreNotAllowed
	}
	if !request.Confirm {
		return Artifact{}, taskcenter.Task{}, ErrConfirmation
	}
	if err := request.Source.Validate(); err != nil {
		return Artifact{}, taskcenter.Task{}, err
	}
	if request.IdempotencyKey != "" {
		// Safety backups can outlive a panel restart between creation and the
		// restore checkpoint write. Resolve the durable record before consuming
		// another plan so recovery cannot create a duplicate safety artifact.
		s.idempotencyMu.Lock()
		defer s.idempotencyMu.Unlock()
		if existing, findErr := s.Repository.FindBackupJobByIdempotency(ctx, actor.ID, request.IdempotencyKey); findErr == nil {
			item, itemErr := s.Repository.GetArtifact(ctx, existing.ArtifactID)
			if itemErr != nil {
				return Artifact{}, taskcenter.Task{}, itemErr
			}
			return item, taskcenter.Task{}, nil
		} else if !errors.Is(findErr, ErrNotFound) {
			return Artifact{}, taskcenter.Task{}, findErr
		}
	}
	plan, err := s.consumePlan(request.PlanID, request.Source, request.StorageID)
	if err != nil {
		return Artifact{}, taskcenter.Task{}, err
	}
	if !plan.CanExecute || plan.Status == PreflightBlocked {
		return Artifact{}, taskcenter.Task{}, ErrPreflightBlocked
	}
	// Plans are only a short-lived proof that the caller completed the
	// preflight stage. Recompute every check immediately before writing an
	// artifact so the plan itself is never treated as authorization.
	plan, err = s.PlanBackupAs(ctx, actor, PreflightRequest{Source: request.Source, StorageID: request.StorageID})
	if err != nil {
		return Artifact{}, taskcenter.Task{}, err
	}
	if !plan.CanExecute || plan.Status == PreflightBlocked {
		return Artifact{}, taskcenter.Task{}, ErrPreflightBlocked
	}
	storage, err := s.storage(ctx, request.StorageID)
	if err != nil {
		return Artifact{}, taskcenter.Task{}, err
	}
	if (request.Source.Kind == SourcePanel || request.Source.Kind == SourceFiles) && !remoteFilesSource(request.Source) {
		if _, err = canonicalExistingPath(request.Source.Path, s.AllowedRoots); err != nil {
			return Artifact{}, taskcenter.Task{}, err
		}
	}
	key := strings.TrimSpace(actor.ID) + ":" + strings.TrimSpace(request.IdempotencyKey)
	if request.IdempotencyKey != "" {
		s.mu.Lock()
		existing := s.idempotency[key]
		s.mu.Unlock()
		if existing != "" {
			item, getErr := s.Repository.GetArtifact(ctx, existing)
			if getErr == nil {
				return item, taskcenter.Task{}, nil
			}
		}
	}
	var task taskcenter.Task
	if request.ParentTaskID == "" {
		task, err = s.beginTask(ctx, actor, "备份 "+request.Source.Name, taskcenter.EncodeBackupSource(taskcenter.BackupSource{Operation: "backup", SourceID: request.Source.ID, HostID: request.Source.HostID}))
		if err != nil {
			return Artifact{}, taskcenter.Task{}, err
		}
	}
	if task.ID != "" {
		defer s.finishTask(ctx, actor, task, &err)
	}
	now := s.now()
	id := uuid.NewString()
	if err := os.MkdirAll(storage.Root, 0700); err != nil {
		return Artifact{}, task, err
	}
	destination := filepath.Join(storage.Root, id+".zip")
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(destination)
		}
	}()
	if sourcePath, pathErr := canonicalExistingPath(request.Source.Path, s.AllowedRoots); pathErr == nil && withinPath(sourcePath, destination) {
		return Artifact{}, task, ErrConflict
	}
	var manifest archiveManifest
	var size int64
	var checksum string
	format := "zip"
	manifestVersionValue := manifestVersion
	metadata := map[string]string{}
	if request.Source.Kind == SourceDatabase {
		if s.DatabaseExecutor == nil {
			return Artifact{}, task, ErrUnsupported
		}
		result, backupErr := s.DatabaseExecutor.Backup(ctx, actor, request.Source, destination)
		if backupErr != nil {
			return Artifact{}, task, backupErr
		}
		size, checksum, format = result.Size, strings.TrimSpace(result.Checksum), strings.TrimSpace(result.Format)
		if format == "" {
			format = "sql"
		}
		for key, value := range result.Metadata {
			metadata[key] = value
		}
		if size <= 0 {
			_, size, backupErr = sha256File(destination)
			if backupErr != nil {
				return Artifact{}, task, backupErr
			}
		}
		if checksum == "" {
			checksum, _, backupErr = sha256File(destination)
			if backupErr != nil {
				return Artifact{}, task, backupErr
			}
		}
		manifestVersionValue = ""
	} else if request.Source.Kind == SourceApplication {
		if s.ApplicationExecutor == nil {
			return Artifact{}, task, ErrUnsupported
		}
		result, backupErr := s.ApplicationExecutor.Backup(ctx, actor, request.Source, destination)
		if backupErr != nil {
			return Artifact{}, task, backupErr
		}
		size, checksum, format = result.Size, strings.TrimSpace(result.Checksum), strings.TrimSpace(result.Format)
		if format == "" {
			format = "zip"
		}
		for key, value := range result.Metadata {
			metadata[key] = value
		}
		if size <= 0 || checksum == "" {
			checksum, size, backupErr = sha256File(destination)
			if backupErr != nil {
				return Artifact{}, task, backupErr
			}
		}
		manifestVersionValue = manifestVersion
	} else if remoteFilesSource(request.Source) {
		if s.FilesExecutor == nil {
			return Artifact{}, task, ErrUnsupported
		}
		destination = filepath.Join(storage.Root, id+".tar.gz")
		result, backupErr := s.FilesExecutor.Backup(ctx, actor, request.Source, destination)
		if backupErr != nil {
			return Artifact{}, task, backupErr
		}
		size, checksum, format = result.Size, result.Checksum, result.Format
		for key, value := range result.Metadata {
			metadata[key] = value
		}
		manifestVersionValue = ""
	} else {
		var buildErr error
		manifest, size, buildErr = buildArchive(request.Source, request.Source.Path, destination)
		if buildErr != nil {
			return Artifact{}, task, buildErr
		}
		var hashErr error
		checksum, _, hashErr = sha256File(destination)
		if hashErr != nil {
			return Artifact{}, task, hashErr
		}
		metadata["entryCount"] = fmt.Sprint(len(manifest.Entries))
	}
	if request.PlanID != "" {
		metadata["planId"] = request.PlanID
	}
	for key, value := range request.Metadata {
		metadata[key] = value
	}
	artifact := Artifact{ID: id, Name: normalizeName(request.Source.Name), Source: request.Source, HostID: request.Source.HostID, PolicyID: request.PolicyID, StorageID: storage.ID, Path: destination, Format: format, Size: size, Checksum: checksum, CreatedAt: now, State: ArtifactSucceeded, Verification: VerificationNotVerified, ManifestVersion: manifestVersionValue, Metadata: metadata}
	artifact.ExpiresAt = request.ExpiresAt
	recordDrillManifest(ctx, &artifact)
	if err = s.Repository.SaveArtifact(ctx, artifact); err != nil {
		s.failCreatedBackup(ctx, actor, task, artifact, BackupJob{}, err)
		return Artifact{}, task, err
	}
	committed = true
	if request.IdempotencyKey != "" {
		s.mu.Lock()
		s.idempotency[key] = artifact.ID
		s.mu.Unlock()
	}
	backupJob := BackupJob{ID: uuid.NewString(), UserID: actor.ID, PlanID: request.PlanID, ArtifactID: artifact.ID, TaskID: request.ParentTaskID, StorageID: storage.ID, PolicyID: request.PolicyID, Source: request.Source, State: ArtifactSucceeded, Phase: "completed", Checkpoint: CheckpointCompleted, LastSuccessfulCheckpoint: CheckpointCompleted, Progress: 100, Cancellable: false, Attempt: maxAttempt(request.Attempt), RetryOf: request.RetryOf, IdempotencyKey: request.IdempotencyKey, CreatedAt: now, UpdatedAt: now}
	if err = s.Repository.SaveBackupJob(ctx, backupJob); err != nil {
		s.failCreatedBackup(ctx, actor, task, artifact, backupJob, err)
		return Artifact{}, task, err
	}
	if verified, ok := s.verifyNewArtifact(artifact.ID); ok {
		artifact = verified
	}
	s.afterPolicyBackup(actor, artifact.PolicyID)
	return artifact, task, nil
}

// failCreatedBackup prevents a task created before durable backup records from
// remaining queued/running when the cross-store write window fails. The
// repository has no cross-table transaction, so the compensating state is
// explicit and the task is never left looking executable.
func (s *Service) failCreatedBackup(ctx context.Context, actor hosts.User, task taskcenter.Task, item Artifact, job BackupJob, cause error) {
	if item.ID != "" {
		item.State = ArtifactFailed
		item.Verification = VerificationFailed
		_ = s.Repository.SaveArtifact(context.Background(), item)
	}
	if job.ID != "" {
		job.State, job.Phase, job.Progress, job.Cancellable = ArtifactFailed, "failed", 100, false
		job.Error, job.SafeMessage, job.UpdatedAt = safeError(cause), "备份记录保存失败，任务已停止", s.now()
		_ = s.Repository.SaveBackupJob(context.Background(), job)
	}
	if s.Tasks != nil && task.ID != "" {
		if _, transitionErr := s.Tasks.Transition(context.Background(), actor.ID, actor.Role, task.ID, taskcenter.Failed, "备份记录保存失败，任务已停止"); transitionErr != nil {
			_ = s.Tasks.AddLog(context.Background(), actor.ID, actor.Role, task.ID, "error", "备份记录保存失败，任务已停止")
		}
	}
}

func maxAttempt(attempt int) int {
	if attempt < 1 {
		return 1
	}
	return attempt
}

func (s *Service) createBackupAsync(ctx context.Context, actor hosts.User, request CreateRequest) (Artifact, taskcenter.Task, error) {
	if s == nil || s.Repository == nil {
		return Artifact{}, taskcenter.Task{}, ErrUnavailable
	}
	if !actorCanWrite(actor) {
		return Artifact{}, taskcenter.Task{}, ErrRestoreNotAllowed
	}
	if !request.Confirm {
		return Artifact{}, taskcenter.Task{}, ErrConfirmation
	}
	if err := request.Source.Validate(); err != nil {
		return Artifact{}, taskcenter.Task{}, err
	}
	if strings.TrimSpace(request.PlanID) == "" {
		return Artifact{}, taskcenter.Task{}, ErrInvalid
	}
	s.backupCreateMu.Lock()
	defer s.backupCreateMu.Unlock()
	if request.IdempotencyKey != "" {
		// Serialize the read/create window so two requests in this process cannot
		// both pass the durable lookup and create separate attempts.
		s.idempotencyMu.Lock()
		defer s.idempotencyMu.Unlock()
	}
	// Resolve the durable idempotency record before consuming a plan. A
	// duplicate request must be a read of the original attempt, not a second
	// plan consumption or preflight side effect.
	if request.IdempotencyKey != "" {
		if existing, findErr := s.Repository.FindBackupJobByIdempotency(ctx, actor.ID, request.IdempotencyKey); findErr == nil {
			item, itemErr := s.Repository.GetArtifact(ctx, existing.ArtifactID)
			if itemErr != nil {
				return Artifact{}, taskcenter.Task{}, itemErr
			}
			return item, s.taskForJob(ctx, actor, existing), nil
		} else if !errors.Is(findErr, ErrNotFound) {
			return Artifact{}, taskcenter.Task{}, findErr
		}
	}
	if _, err := s.consumePlan(request.PlanID, request.Source, request.StorageID); err != nil {
		return Artifact{}, taskcenter.Task{}, err
	}
	plan, err := s.PlanBackupAs(ctx, actor, PreflightRequest{Source: request.Source, StorageID: request.StorageID})
	if err != nil || !plan.CanExecute {
		if err == nil {
			err = ErrPreflightBlocked
		}
		return Artifact{}, taskcenter.Task{}, err
	}
	storage, err := s.storage(ctx, request.StorageID)
	if err != nil {
		return Artifact{}, taskcenter.Task{}, err
	}
	if (request.Source.Kind == SourcePanel || request.Source.Kind == SourceFiles) && !remoteFilesSource(request.Source) {
		if _, err = canonicalExistingPath(request.Source.Path, s.AllowedRoots); err != nil {
			return Artifact{}, taskcenter.Task{}, err
		}
	}
	if existing, conflictErr := s.activeBackupJob(ctx, actor.ID, request.Source); conflictErr == nil {
		item, itemErr := s.Repository.GetArtifact(ctx, existing.ArtifactID)
		if itemErr == nil {
			if request.IdempotencyKey != "" && existing.IdempotencyKey == request.IdempotencyKey {
				return item, s.taskForJob(ctx, actor, existing), nil
			}
			return item, s.taskForJob(ctx, actor, existing), ErrConflict
		}
		return Artifact{}, taskcenter.Task{}, ErrConflict
	} else if !errors.Is(conflictErr, ErrNotFound) {
		return Artifact{}, taskcenter.Task{}, conflictErr
	}
	jobID, artifactID := uuid.NewString(), uuid.NewString()
	partialPath := filepath.Join(storage.Root, artifactID+".partial")
	finalPath := filepath.Join(storage.Root, artifactID+".artifact")
	now := s.now()
	item := Artifact{ID: artifactID, Name: normalizeName(request.Source.Name), Source: request.Source, HostID: request.Source.HostID, PolicyID: request.PolicyID, StorageID: storage.ID, Path: partialPath, Format: "zip", CreatedAt: now, State: ArtifactPending, Verification: VerificationNotVerified, ManifestVersion: manifestVersion, Metadata: map[string]string{"planId": request.PlanID}}
	if request.Source.Kind == SourceDatabase {
		item.Format, item.ManifestVersion = "sql", ""
	} else if remoteFilesSource(request.Source) {
		item.Format, item.ManifestVersion = "tar.gz", ""
	}
	item.ExpiresAt = request.ExpiresAt
	for key, value := range request.Metadata {
		item.Metadata[key] = value
	}
	attempt := request.Attempt
	if attempt < 1 {
		attempt = 1
	}
	job := BackupJob{ID: jobID, UserID: actor.ID, PlanID: request.PlanID, ArtifactID: artifactID, Source: request.Source, StorageID: storage.ID, PolicyID: request.PolicyID, State: ArtifactPending, Phase: "preparing", Progress: 0, Cancellable: true, Attempt: attempt, RetryOf: request.RetryOf, IdempotencyKey: request.IdempotencyKey, CreatedAt: now, UpdatedAt: now}
	task, err := s.Tasks.Create(ctx, taskcenter.Task{ID: request.ParentTaskID, UserID: actor.ID, Source: taskcenter.SourceBackup, SourceID: taskcenter.EncodeBackupSource(taskcenter.BackupSource{Operation: "backup", BackupJobID: jobID, SourceID: request.Source.ID, HostID: request.Source.HostID, StorageID: storage.ID}), HostID: request.Source.HostID, Name: "备份 " + request.Source.Name, Attempt: attempt, RetryOf: request.RetryOf})
	if err != nil {
		return Artifact{}, taskcenter.Task{}, err
	}
	job.TaskID = task.ID
	if err = s.Repository.SaveArtifact(ctx, item); err != nil {
		s.failCreatedBackup(ctx, actor, task, item, job, err)
		return Artifact{}, task, err
	}
	if err = s.Repository.SaveBackupJob(ctx, job); err != nil {
		s.failCreatedBackup(ctx, actor, task, item, job, err)
		return Artifact{}, task, err
	}
	if request.IdempotencyKey != "" {
		s.mu.Lock()
		s.idempotency[actor.ID+":"+request.IdempotencyKey] = jobID
		s.mu.Unlock()
	}
	s.mu.Lock()
	s.activeBackup[jobID] = struct{}{}
	s.mu.Unlock()
	if err = s.Tasks.Run(ctx, task, func(workerCtx context.Context) error {
		return s.runBackupTask(workerCtx, actor, job, finalPath)
	}); err != nil {
		s.removeActiveBackup(jobID)
		s.failCreatedBackup(ctx, actor, task, item, job, err)
		return Artifact{}, task, err
	}
	return item, task, nil
}

func (s *Service) taskForJob(ctx context.Context, actor hosts.User, job BackupJob) taskcenter.Task {
	if s.Tasks == nil || job.TaskID == "" {
		return taskcenter.Task{}
	}
	item, err := s.Tasks.Get(ctx, actor.ID, actor.Role, job.TaskID)
	if err != nil {
		return taskcenter.Task{}
	}
	return item
}

func (s *Service) activeBackupJob(ctx context.Context, userID string, source Source) (BackupJob, error) {
	items, err := s.Repository.ListBackupJobs(ctx)
	if err != nil {
		return BackupJob{}, err
	}
	for _, item := range items {
		if item.UserID == userID && activeBackupState(item.State) && reflect.DeepEqual(item.Source, source) {
			return item, nil
		}
	}
	return BackupJob{}, ErrNotFound
}

func (s *Service) removeActiveBackup(id string) {
	s.mu.Lock()
	delete(s.activeBackup, id)
	s.mu.Unlock()
}

func (s *Service) runBackupTask(ctx context.Context, actor hosts.User, job BackupJob, finalPath string) (err error) {
	defer s.removeActiveBackup(job.ID)
	item, err := s.Repository.GetArtifact(ctx, job.ArtifactID)
	if err != nil {
		return err
	}
	if job.State != ArtifactCancelling && job.State != ArtifactInterrupted && (job.Checkpoint == CheckpointBackupArchiveReady || job.Phase == "verifying" && item.State == ArtifactVerifying) {
		return s.resumeBackupVerification(ctx, actor, job, item, finalPath)
	}
	renamed := false
	ctx, stopDiskWatch := watchBackupDisk(ctx, filepath.Dir(finalPath))
	defer stopDiskWatch()
	finish := func(runErr error) error {
		if errors.Is(context.Cause(ctx), errBackupDiskFull) {
			runErr = errBackupDiskFull
		}
		current, getErr := s.Repository.GetBackupJob(context.Background(), job.ID)
		if getErr != nil {
			return errors.Join(runErr, getErr)
		}
		job = current
		if runErr == nil {
			if job.State == ArtifactCancelling {
				runErr = context.Canceled
			} else if s.Tasks != nil && job.TaskID != "" {
				currentTask, taskErr := s.Tasks.Get(context.Background(), actor.ID, actor.Role, job.TaskID)
				if taskErr != nil {
					return taskErr
				}
				if currentTask.CancelRequested || currentTask.Status == taskcenter.Cancelling {
					runErr = context.Canceled
				}
			}
		}
		if runErr == nil {
			job.State, job.Phase, job.Progress, job.Cancellable, job.Checkpoint = ArtifactSucceeded, "completed", 100, false, CheckpointCompleted
			job.SafeMessage = "备份完成"
			expectedItemState := item.State
			item.State, item.Path = ArtifactSucceeded, finalPath
			item.Verification = VerificationNotVerified
			if saveErr := s.saveArtifactIfState(context.Background(), item, expectedItemState); saveErr != nil {
				return saveErr
			}
			if saveErr := s.saveBackupJobIfState(context.Background(), job, current.State); saveErr != nil {
				return saveErr
			}
			completeErr := s.completeBackupTask(actor, job.TaskID, taskcenter.Success, "备份完成")
			s.verifyNewArtifact(item.ID)
			s.afterPolicyBackup(actor, item.PolicyID)
			return completeErr
		}
		failure := classifyFailure(runErr)
		job.Error, job.FailureCode, job.SafeMessage, job.FailureCategory, job.Retryable = safeError(runErr), failure.Code, failure.SafeMessage, failure.Category, failure.Retryable
		job.FailureStage = job.Phase
		job.Cancellable = false
		if errors.Is(runErr, context.Canceled) {
			job.State, job.Phase = ArtifactCancelled, "cancelled"
			item.State = ArtifactCancelled
		} else {
			job.State, job.Phase = ArtifactFailed, "failed"
			item.State = ArtifactFailed
		}
		cleanupPath := item.Path
		if renamed {
			cleanupPath = finalPath
			item.Path = finalPath
		}
		cleanupErr := os.Remove(cleanupPath)
		if cleanupErr != nil && !errors.Is(cleanupErr, os.ErrNotExist) {
			job.CleanupWarning = "Cancelled with cleanup warning"
			job.SafeMessage += "；临时文件清理存在警告"
		}
		var persistenceErr error
		if saveErr := s.Repository.SaveArtifact(context.Background(), item); saveErr != nil {
			persistenceErr = errors.Join(persistenceErr, saveErr)
		}
		if saveErr := s.Repository.SaveBackupJob(context.Background(), job); saveErr != nil {
			persistenceErr = errors.Join(persistenceErr, saveErr)
		}
		status := taskcenter.Failed
		message := "备份失败: " + failure.SafeMessage
		if errors.Is(runErr, context.Canceled) {
			status, message = taskcenter.Cancelled, "备份已取消"
		}
		if transitionErr := s.completeBackupTask(actor, job.TaskID, status, message); transitionErr != nil {
			persistenceErr = errors.Join(persistenceErr, transitionErr)
		}
		if persistenceErr != nil {
			return errors.Join(runErr, persistenceErr)
		}
		return nil
	}
	defer func() {
		if err != nil {
			err = finish(err)
		}
	}()
	if job.State == ArtifactCancelling || errors.Is(ctx.Err(), context.Canceled) {
		return context.Canceled
	}
	if err = s.updateBackup(&job, &item, ArtifactPreparing, "preparing", 5, CheckpointValidated); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = s.updateBackup(&job, &item, ArtifactRunning, "running", 15, CheckpointValidated); err != nil {
		return err
	}
	var size int64
	var checksum, format string
	metadata := map[string]string{}
	if job.Source.Kind == SourceDatabase {
		if s.DatabaseExecutor == nil {
			return ErrUnsupported
		}
		result, backupErr := s.DatabaseExecutor.Backup(ctx, actor, job.Source, item.Path)
		if backupErr != nil {
			return backupErr
		}
		size, checksum, format = result.Size, strings.TrimSpace(result.Checksum), strings.TrimSpace(result.Format)
		metadata = result.Metadata
		if format == "" {
			format = "sql"
		}
	} else if job.Source.Kind == SourceApplication {
		if s.ApplicationExecutor == nil {
			return ErrUnsupported
		}
		result, backupErr := s.ApplicationExecutor.Backup(ctx, actor, job.Source, item.Path)
		if backupErr != nil {
			return backupErr
		}
		size, checksum, format = result.Size, strings.TrimSpace(result.Checksum), strings.TrimSpace(result.Format)
		metadata = result.Metadata
		if format == "" {
			format = "zip"
		}
	} else if remoteFilesSource(job.Source) {
		if s.FilesExecutor == nil {
			return ErrUnsupported
		}
		result, backupErr := s.FilesExecutor.Backup(ctx, actor, job.Source, item.Path)
		if backupErr != nil {
			return backupErr
		}
		size, checksum, format = result.Size, strings.TrimSpace(result.Checksum), strings.TrimSpace(result.Format)
		metadata = result.Metadata
	} else {
		var buildErr error
		var manifest archiveManifest
		manifest, size, buildErr = buildArchiveContext(ctx, job.Source, job.Source.Path, item.Path)
		if buildErr != nil {
			return buildErr
		}
		format = "zip"
		checksum, _, err = sha256FileContext(ctx, item.Path)
		if err != nil {
			return err
		}
		metadata["entryCount"] = fmt.Sprint(len(manifest.Entries))
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if size <= 0 || checksum == "" {
		checksum, size, err = sha256FileContext(ctx, item.Path)
		if err != nil {
			return err
		}
	}
	job.Checkpoint = CheckpointBackupArchiveReady
	job.LastSuccessfulCheckpoint = CheckpointBackupArchiveReady
	if err = s.updateBackup(&job, &item, ArtifactUploading, "uploading", 75, CheckpointBackupArchiveReady); err != nil {
		return err
	}
	if err = s.updateBackup(&job, &item, ArtifactVerifying, "verifying", 90, CheckpointBackupVerifying); err != nil {
		return err
	}
	if err = verifyArtifactContext(ctx, item.Path, checksum, format); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = s.backupCancellationRequested(job); err != nil {
		return err
	}
	if job.Source.Dedup && remoteFilesSource(job.Source) && format == "tar.gz" {
		result, dedupErr := dedupArchive(ctx, item.Path, finalPath)
		if dedupErr != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if metadata == nil {
			metadata = map[string]string{}
		}
		if dedupErr != nil {
			// The plain archive is still a good backup; keep it.
			metadata["dedupError"] = safeError(dedupErr)
		} else {
			metadata["archiveBytes"] = strconv.FormatInt(size, 10)
			metadata["dedupChunks"] = strconv.Itoa(result.Chunks)
			metadata["dedupNewChunks"] = strconv.Itoa(result.NewChunks)
			metadata["dedupStoredBytes"] = strconv.FormatInt(result.StoredBytes, 10)
			_ = os.Remove(item.Path)
			renamed = true
			item.Format, item.Size, item.Checksum, item.Metadata = dedupFormat, result.Size, result.SHA256, metadata
			return finish(nil)
		}
	}
	if err = os.Rename(item.Path, finalPath); err != nil {
		return err
	}
	renamed = true
	item.Format, item.Size, item.Checksum, item.Metadata = format, size, checksum, metadata
	return finish(nil)
}

func (s *Service) updateBackup(job *BackupJob, item *Artifact, state ArtifactState, phase string, progress int, checkpoint Checkpoint) error {
	if job == nil || item == nil || !CanTransition(item.State, state) {
		return ErrInvalidTransition
	}
	item.State = state
	job.State, job.Phase, job.Progress, job.Cancellable, job.Checkpoint = state, phase, progress, canCancelBackup(state), checkpoint
	job.UpdatedAt = s.now()
	if err := s.Repository.SaveArtifact(context.Background(), *item); err != nil {
		return err
	}
	return s.Repository.SaveBackupJob(context.Background(), *job)
}

func (s *Service) saveArtifactIfState(ctx context.Context, item Artifact, expected ArtifactState) error {
	if saver, ok := s.Repository.(artifactStateCompareSaver); ok {
		saved, err := saver.SaveArtifactIfState(ctx, item, expected)
		if err != nil {
			return err
		}
		if !saved {
			return ErrConflict
		}
		return nil
	}
	return s.Repository.SaveArtifact(ctx, item)
}

func (s *Service) saveBackupJobIfState(ctx context.Context, job BackupJob, expected ArtifactState) error {
	if saver, ok := s.Repository.(backupJobStateCompareSaver); ok {
		saved, err := saver.SaveBackupJobIfState(ctx, job, expected)
		if err != nil {
			return err
		}
		if !saved {
			return ErrConflict
		}
		return nil
	}
	return s.Repository.SaveBackupJob(ctx, job)
}

func (s *Service) backupCancellationRequested(job BackupJob) error {
	current, err := s.Repository.GetBackupJob(context.Background(), job.ID)
	if err != nil {
		return err
	}
	if current.State == ArtifactCancelling {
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

func (s *Service) completeBackupTask(actor hosts.User, taskID string, status taskcenter.Status, message string) error {
	if s.Tasks == nil || taskID == "" {
		return nil
	}
	task, err := s.Tasks.Get(context.Background(), actor.ID, actor.Role, taskID)
	if err != nil {
		return err
	}
	updated, err := s.Tasks.Transition(context.Background(), actor.ID, actor.Role, taskID, status, message)
	if err != nil {
		return err
	}
	if s.Audit != nil {
		action := "backup."
		if task.Source == taskcenter.SourceBackup {
			if source, decodeErr := taskcenter.DecodeBackupSource(task.SourceID); decodeErr == nil && (source.Operation == "restore" || source.Operation == "verify" || source.Operation == "rollback") {
				action = "restore."
			}
		}
		outcome := string(status)
		audit.RecordBestEffort(context.Background(), s.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: action + outcome, HostID: task.HostID, Target: updated.ID, Outcome: outcome, Message: message})
	}
	return nil
}

// remoteFilesError keeps preflight messages actionable without leaking
// transport internals.
func remoteFilesError(err error) string {
	switch {
	case errors.Is(err, ErrRemoteFilesUnsupported):
		return "这台主机的连接方式暂不支持目录备份：需要在线的 Agent 或 SSH 直连，Windows 主机还需要 Agent 的 PowerShell 通道"
	case errors.Is(err, ErrRestoreNotAllowed):
		return "无权访问该主机"
	case errors.Is(err, ErrInvalid):
		if strings.Contains(err.Error(), "allowed directories are configured") {
			return "该主机未配置允许访问的目录（PANEL_V4_DIRECT_ALLOWED_ROOTS）"
		}
		if strings.Contains(err.Error(), "outside") {
			return "路径不在该主机允许访问的目录内"
		}
		if strings.Contains(err.Error(), "does not exist") {
			return "远程路径不存在"
		}
		return "路径无效，请填写绝对路径"
	}
	return safeError(err)
}
