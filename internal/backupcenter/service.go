package backupcenter

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/google/uuid"
)

const backupPlanTTL = 15 * time.Minute

// Service is the V8.8 backup boundary. It owns artifact metadata, archive
// safety and restore planning; remote execution is deliberately supplied by a
// small executor seam so the browser cannot turn this module into a shell.
type Service struct {
	Repository Repository
	// HostAccess is the single host authorization seam for every remote
	// backup resource.  The HTTP gateway authenticates the actor, but the
	// backup service must still re-check the host on reads and background
	// operations because artifacts and restore jobs outlive the original
	// request.
	HostAccess interface {
		AuthorizeHost(hosts.User, string) (hosts.Host, error)
	}
	StorageRoot         string
	AllowedRoots        []string
	Tasks               *taskcenter.Service
	DatabaseExecutor    DatabaseExecutor
	ApplicationExecutor ApplicationExecutor
	FilesExecutor       FilesExecutor
	Audit               audit.Recorder
	// Offsite copies finished backups away from the panel host (optional).
	Offsite *Offsite
	// PanelDrills proves the off-site copies of the panel's own bundles can
	// rebuild the panel (optional).
	PanelDrills *PanelDrills
	// ProbeHost and DatabaseConnection feed the move-to-a-new-host wizard
	// (optional): what a host runs and has room for, and the database
	// connection the actor saved for a host.
	ProbeHost          func(ctx context.Context, actor hosts.User, hostID string, deep bool) (HostFacts, error)
	DatabaseConnection func(ctx context.Context, actor hosts.User, hostID, engine string) (credentialID string, port int, ok bool)
	// Settings keeps restore drill reports (optional).
	Settings KV
	// DrillStore keeps drill reports for a year (the backup_drills table);
	// without it they stay in Settings, ten per policy.
	DrillStore      DrillStore
	Now             func() time.Time
	mu              sync.Mutex
	idempotencyMu   sync.Mutex
	backupCreateMu  sync.Mutex
	restoreCreateMu sync.Mutex
	rollbackMu      sync.Mutex
	idempotency     map[string]string
	plans           map[string]BackupPlan
	activeRestore   map[string]struct{}
	activeBackup    map[string]struct{}
}

func NewService(repository Repository, storageRoot string, allowedRoots []string, tasks *taskcenter.Service) *Service {
	roots := append([]string(nil), allowedRoots...)
	if len(roots) == 0 && strings.TrimSpace(storageRoot) != "" {
		roots = append(roots, storageRoot)
	}
	service := &Service{Repository: repository, StorageRoot: storageRoot, AllowedRoots: roots, Tasks: tasks, Now: time.Now, idempotency: map[string]string{}, plans: map[string]BackupPlan{}, activeRestore: map[string]struct{}{}, activeBackup: map[string]struct{}{}}
	if tasks != nil {
		tasks.RegisterSourceAdapter(taskcenter.SourceBackup, service)
	}
	return service
}

// Ready keeps repository initialization failures visible to the runtime
// readiness endpoint instead of waiting for the first backup request to fail.
// Custom repositories remain compatible and are considered ready when they do
// not expose an initialization check.
func (s *Service) Ready() error {
	if s == nil || s.Repository == nil {
		return ErrUnavailable
	}
	if checker, ok := s.Repository.(interface{ Ready() error }); ok {
		return checker.Ready()
	}
	return nil
}

// SetHostAccess attaches the panel's shared host authorization resolver.  It
// is a setter instead of a constructor argument to keep existing repository
// and test seams source-compatible.
func (s *Service) SetHostAccess(access interface {
	AuthorizeHost(hosts.User, string) (hosts.Host, error)
}) {
	if s != nil {
		s.HostAccess = access
	}
}

func (s *Service) authorizeSource(actor hosts.User, source Source) error {
	if !actorCanRead(actor) {
		return ErrRestoreNotAllowed
	}
	hostID := strings.TrimSpace(source.HostID)
	if hostID == "" {
		// Panel-local artifacts do not carry a host boundary. Keep them private
		// to administrators/owners rather than allowing a member to enumerate
		// or restore arbitrary panel files.
		if !actorCanWrite(actor) {
			return ErrRestoreNotAllowed
		}
		return nil
	}
	if actor.Role == "admin" {
		return nil
	}
	if s.HostAccess == nil {
		return ErrRestoreNotAllowed
	}
	if _, err := s.HostAccess.AuthorizeHost(actor, hostID); err != nil {
		return ErrRestoreNotAllowed
	}
	return nil
}

func (s *Service) authorizeArtifact(actor hosts.User, item Artifact) error {
	source := item.Source
	if strings.TrimSpace(source.HostID) == "" {
		source.HostID = strings.TrimSpace(item.HostID)
	}
	return s.authorizeSource(actor, source)
}

// ListArtifactsForActor filters persisted artifacts after the repository
// query.  This is intentionally done in the service so callers cannot forget
// the ownership check by supplying a broad filter such as Limit=1000.
func (s *Service) ListArtifactsForActor(ctx context.Context, actor hosts.User, filter ArtifactFilter) ([]Artifact, error) {
	if actor.Role == "admin" {
		return s.ListArtifacts(ctx, filter)
	}
	unlimited := filter.Limit < 0
	want := filter.Limit
	if want <= 0 {
		want = 100
	}
	if unlimited {
		want = int(^uint(0) >> 1)
	}
	// want can be "unlimited" (max int): never use it as a capacity, which
	// panicked for members on the backup overview (inspection B1-01).
	visible := make([]Artifact, 0, min(want, 100))
	offset := filter.Offset
	for len(visible) < want {
		pageFilter := filter
		pageFilter.Offset = offset
		pageFilter.Limit = 100
		items, err := s.ListArtifacts(ctx, pageFilter)
		if err != nil {
			return nil, err
		}
		if len(items) == 0 {
			break
		}
		for _, item := range items {
			if s.authorizeArtifact(actor, item) == nil {
				visible = append(visible, item)
				if len(visible) >= want {
					break
				}
			}
		}
		offset += len(items)
		if len(items) < pageFilter.Limit {
			break
		}
	}
	return visible, nil
}

func (s *Service) GetArtifactForActor(ctx context.Context, actor hosts.User, id string) (Artifact, error) {
	item, err := s.GetArtifact(ctx, id)
	if err != nil {
		return Artifact{}, err
	}
	if err := s.authorizeArtifact(actor, item); err != nil {
		return Artifact{}, err
	}
	return item, nil
}

func (s *Service) ListPoliciesForActor(ctx context.Context, actor hosts.User) ([]Policy, error) {
	items, err := s.ListPolicies(ctx)
	if err != nil {
		return nil, err
	}
	if actor.Role == "admin" {
		return items, nil
	}
	visible := make([]Policy, 0, len(items))
	for _, item := range items {
		if s.authorizeSource(actor, item.Source) == nil {
			visible = append(visible, item)
		}
	}
	return visible, nil
}

func (s *Service) GetPolicyForActor(ctx context.Context, actor hosts.User, id string) (Policy, error) {
	item, err := s.GetPolicy(ctx, id)
	if err != nil {
		return Policy{}, err
	}
	if err := s.authorizeSource(actor, item.Source); err != nil {
		return Policy{}, err
	}
	return item, nil
}

func (s *Service) now() time.Time {
	if s != nil && s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) storage(ctx context.Context, id string) (Storage, error) {
	if s == nil || s.Repository == nil {
		return Storage{}, ErrUnavailable
	}
	if strings.TrimSpace(id) == "" {
		id = "local"
	}
	storage, err := s.Repository.GetStorage(ctx, id)
	if err != nil {
		return Storage{}, err
	}
	if storage.Kind != StorageLocal || !storage.Enabled || strings.TrimSpace(storage.Root) == "" {
		return Storage{}, ErrUnsupported
	}
	root, err := filepath.Abs(filepath.Clean(storage.Root))
	if err != nil || rejectSymlinkAncestors(root) != nil {
		return Storage{}, ErrUnsafePath
	}
	allowed := false
	for _, allowedRoot := range s.AllowedRoots {
		candidate, candidateErr := filepath.Abs(filepath.Clean(allowedRoot))
		if candidateErr == nil && withinPath(candidate, root) {
			allowed = true
			break
		}
	}
	if !allowed {
		return Storage{}, ErrUnsafePath
	}
	storage.Root = root
	// The persisted flag is only configuration metadata.  A preflight must
	// re-probe the actual filesystem and never trust a stale writable bit.
	storage.Writable = storageWritable(root)
	return storage, nil
}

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
		return "目录备份需要 SSH 直连主机，Agent 主机暂不支持"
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

func (s *Service) beginTask(ctx context.Context, actor hosts.User, name, sourceID string, reservedID ...string) (taskcenter.Task, error) {
	if s.Tasks == nil {
		return taskcenter.Task{}, nil
	}
	itemID := ""
	if len(reservedID) > 0 {
		itemID = reservedID[0]
	}
	item, err := s.Tasks.Create(ctx, taskcenter.Task{ID: itemID, UserID: actor.ID, Source: taskcenter.SourceBackup, SourceID: sourceID, HostID: "", Name: name})
	if err != nil {
		return taskcenter.Task{}, err
	}
	item, err = s.Tasks.Transition(ctx, actor.ID, actor.Role, item.ID, taskcenter.Running, "备份任务执行中")
	if err != nil {
		return taskcenter.Task{}, err
	}
	_ = s.Tasks.AddLog(ctx, actor.ID, actor.Role, item.ID, "info", "已通过 V8.8 Backup Center 进入共享任务生命周期")
	return item, nil
}

func (s *Service) finishTask(ctx context.Context, actor hosts.User, task taskcenter.Task, operationErr *error) {
	if s.Tasks == nil || task.ID == "" {
		return
	}
	if *operationErr != nil {
		_, _ = s.Tasks.Transition(ctx, actor.ID, actor.Role, task.ID, taskcenter.Failed, "备份任务失败: "+safeError(*operationErr))
		return
	}
	_, _ = s.Tasks.Transition(ctx, actor.ID, actor.Role, task.ID, taskcenter.Success, "备份任务完成")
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

func (s *Service) DeleteArtifact(ctx context.Context, actor hosts.User, id string, confirm bool) error {
	if !actorCanWrite(actor) {
		return ErrRestoreNotAllowed
	}
	if !confirm {
		return ErrConfirmation
	}
	item, err := s.Repository.GetArtifact(ctx, id)
	if err != nil {
		return err
	}
	if err := s.authorizeArtifact(actor, item); err != nil {
		return err
	}
	if item.Locked {
		return ErrArtifactLocked
	}
	storage, err := s.storage(ctx, item.StorageID)
	if err != nil {
		return err
	}
	path := filepath.Clean(item.Path)
	root := filepath.Clean(storage.Root)
	if !withinPath(root, path) {
		return ErrUnsafePath
	}
	if err := rejectSymlinkAncestors(path); err != nil {
		return err
	}
	if info, statErr := os.Lstat(path); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
		return ErrUnsafePath
	}
	unlocked := false
	if locker, lockerOK := s.Repository.(artifactLocker); lockerOK {
		locked, lockErr := locker.TryLockArtifact(ctx, item.ID)
		if lockErr != nil {
			return lockErr
		}
		if !locked {
			return ErrArtifactLocked
		}
		defer func() {
			if !unlocked {
				_ = locker.UnlockArtifact(context.Background(), item.ID)
			}
		}()
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if item.Format == dedupFormat {
		scheduleDedupCollection(root)
	}
	if deleter, ok := s.Repository.(lockedArtifactDeleter); ok {
		if err := deleter.DeleteLockedArtifact(ctx, id); err != nil {
			return err
		}
		unlocked = true
		return nil
	}
	if locker, ok := s.Repository.(artifactLocker); ok {
		if err := locker.UnlockArtifact(ctx, id); err != nil {
			return err
		}
	}
	if err := s.Repository.DeleteArtifact(ctx, id); err != nil {
		return err
	}
	unlocked = true
	return nil
}

// RunPolicy is the scheduler seam for V8.8 policies. It makes the period
// idempotent across scheduler ticks and applies retention only to artifacts
// owned by the same policy.
func (s *Service) RunPolicy(ctx context.Context, actor hosts.User, policy Policy, now time.Time) (Artifact, taskcenter.Task, bool, error) {
	if s == nil || s.Repository == nil {
		return Artifact{}, taskcenter.Task{}, false, ErrUnavailable
	}
	if !actorCanWrite(actor) {
		return Artifact{}, taskcenter.Task{}, false, ErrRestoreNotAllowed
	}
	if err := policy.Validate(); err != nil {
		return Artifact{}, taskcenter.Task{}, false, err
	}
	items, err := s.listAllArtifacts(ctx, ArtifactFilter{})
	if err != nil {
		return Artifact{}, taskcenter.Task{}, false, err
	}
	if !policyPending(policy, items, now) {
		return Artifact{}, taskcenter.Task{}, false, nil
	}
	plan, err := s.PlanBackupAs(ctx, actor, PreflightRequest{Source: policy.Source, StorageID: policy.StorageID})
	if err != nil || !plan.CanExecute {
		if err == nil {
			err = ErrPreflightBlocked
		}
		return Artifact{}, taskcenter.Task{}, false, err
	}
	artifact, task, err := s.CreateBackup(ctx, actor, CreateRequest{ExpiresAt: expirationFor(policy, now), Source: policy.Source, PlanID: plan.ID, PolicyID: policy.ID, StorageID: policy.StorageID, Confirm: true, IdempotencyKey: fmt.Sprintf("policy:%s:%d", policy.ID, now.Unix())})
	if err != nil {
		return Artifact{}, task, false, err
	}
	// Retention runs when the backup succeeds (see afterPolicyBackup).
	return artifact, task, true, nil
}

// RunPolicyNow runs a policy once now, whatever its schedule says, with the
// same preflight, expiry and retention as a scheduled run.
func (s *Service) RunPolicyNow(ctx context.Context, actor hosts.User, policy Policy, key string) (Artifact, taskcenter.Task, error) {
	if s == nil || s.Repository == nil {
		return Artifact{}, taskcenter.Task{}, ErrUnavailable
	}
	if !actorCanWrite(actor) {
		return Artifact{}, taskcenter.Task{}, ErrRestoreNotAllowed
	}
	plan, err := s.PlanBackupAs(ctx, actor, PreflightRequest{Source: policy.Source, StorageID: policy.StorageID})
	if err != nil {
		return Artifact{}, taskcenter.Task{}, err
	}
	if !plan.CanExecute {
		return Artifact{}, taskcenter.Task{}, ErrPreflightBlocked
	}
	now := time.Now().UTC()
	return s.CreateBackup(ctx, actor, CreateRequest{ExpiresAt: expirationFor(policy, now), Source: policy.Source, PlanID: plan.ID, PolicyID: policy.ID, StorageID: policy.StorageID, Confirm: true, IdempotencyKey: key})
}

func (s *Service) prunePolicy(ctx context.Context, actor hosts.User, policyID string, retention, maxAgeDays int, now time.Time) error {
	if retention < 1 {
		return nil
	}
	// The just-created artifact is not in the snapshot passed by the caller;
	// re-read the repository so retention is correct for both memory and SQL.
	items, err := s.listAllArtifacts(ctx, ArtifactFilter{})
	if err != nil {
		return err
	}
	// Only finished, working backups count: failed and running records must
	// not push a good backup out of the retention window.
	filtered := items[:0]
	for _, item := range items {
		if item.PolicyID == policyID && item.State == ArtifactSucceeded {
			filtered = append(filtered, item)
		}
	}
	sort.Slice(filtered, func(i, j int) bool { return filtered[i].CreatedAt.After(filtered[j].CreatedAt) })
	cutoff := time.Time{}
	if maxAgeDays > 0 {
		cutoff = now.UTC().AddDate(0, 0, -maxAgeDays)
	}
	for index, item := range filtered {
		if index < retention && (cutoff.IsZero() || !item.CreatedAt.Before(cutoff)) {
			continue
		}
		if item.Locked {
			continue
		}
		if err := s.DeleteArtifact(ctx, actor, item.ID, true); err != nil {
			return err
		}
	}
	return nil
}

func expirationFor(policy Policy, created time.Time) *time.Time {
	if policy.MaxAgeDays <= 0 {
		return nil
	}
	expires := created.UTC().AddDate(0, 0, policy.MaxAgeDays)
	return &expires
}

func (s *Service) ListArtifacts(ctx context.Context, filter ArtifactFilter) ([]Artifact, error) {
	if s == nil || s.Repository == nil {
		return nil, ErrUnavailable
	}
	return s.Repository.ListArtifacts(ctx, filter)
}

func (s *Service) listAllArtifacts(ctx context.Context, filter ArtifactFilter) ([]Artifact, error) {
	items := make([]Artifact, 0)
	offset := filter.Offset
	for {
		pageFilter := filter
		pageFilter.Offset = offset
		pageFilter.Limit = 500
		page, err := s.ListArtifacts(ctx, pageFilter)
		if err != nil {
			return nil, err
		}
		items = append(items, page...)
		offset += len(page)
		if len(page) < pageFilter.Limit {
			return items, nil
		}
	}
}
func (s *Service) GetArtifact(ctx context.Context, id string) (Artifact, error) {
	if s == nil || s.Repository == nil {
		return Artifact{}, ErrUnavailable
	}
	return s.Repository.GetArtifact(ctx, id)
}

// OpenArtifact returns a verified regular artifact file after resolving its
// storage target server-side. Callers must close the returned file.
func (s *Service) OpenArtifact(ctx context.Context, actor hosts.User, id string) (*os.File, Artifact, error) {
	if !actorCanRead(actor) {
		return nil, Artifact{}, ErrRestoreNotAllowed
	}
	item, err := s.GetArtifact(ctx, id)
	if err != nil {
		return nil, Artifact{}, err
	}
	if err := s.authorizeArtifact(actor, item); err != nil {
		return nil, Artifact{}, err
	}
	if item.Verification != VerificationVerified {
		return nil, Artifact{}, ErrPreflightBlocked
	}
	storage, err := s.storage(ctx, item.StorageID)
	if err != nil {
		return nil, Artifact{}, err
	}
	root, err := filepath.Abs(filepath.Clean(storage.Root))
	if err != nil {
		return nil, Artifact{}, ErrUnsafePath
	}
	path, err := filepath.Abs(filepath.Clean(item.Path))
	if err != nil || !withinPath(root, path) {
		return nil, Artifact{}, ErrUnsafePath
	}
	if err := rejectSymlinkAncestors(path); err != nil {
		return nil, Artifact{}, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, Artifact{}, ErrNotFound
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, Artifact{}, ErrUnsafePath
	}
	if err := verifyArtifactContext(ctx, path, item.Checksum, item.Format); err != nil {
		item.Verification = VerificationFailed
		item.State = ArtifactFailed
		if saveErr := s.Repository.SaveArtifact(ctx, item); saveErr != nil {
			return nil, Artifact{}, errors.Join(err, saveErr)
		}
		return nil, Artifact{}, err
	}
	if item.Format == dedupFormat {
		// Hand out a rebuilt tar.gz; the name is gone once it is open, and
		// where the system refuses that, chunk collection sweeps it later.
		archive, cleanup, materializeErr := materializeArchive(ctx, Artifact{Path: path, Format: item.Format, Checksum: item.Checksum})
		if materializeErr != nil {
			return nil, Artifact{}, materializeErr
		}
		file, openErr := os.Open(archive)
		cleanup()
		if openErr != nil {
			return nil, Artifact{}, openErr
		}
		return file, item, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, Artifact{}, err
	}
	return file, item, nil
}
func (s *Service) ListPolicies(ctx context.Context) ([]Policy, error) {
	if s == nil || s.Repository == nil {
		return nil, ErrUnavailable
	}
	return s.Repository.ListPolicies(ctx)
}

func (s *Service) GetPolicy(ctx context.Context, id string) (Policy, error) {
	if s == nil || s.Repository == nil {
		return Policy{}, ErrUnavailable
	}
	return s.Repository.GetPolicy(ctx, id)
}
func (s *Service) SavePolicy(ctx context.Context, actor hosts.User, item Policy) (Policy, error) {
	if !actorCanWrite(actor) {
		return Policy{}, ErrRestoreNotAllowed
	}
	if item.ID == "" {
		item.ID = uuid.NewString()
	}
	if err := s.authorizeSource(actor, item.Source); err != nil {
		return Policy{}, err
	}
	if item.CreatedAt.IsZero() {
		item.CreatedAt = s.now()
	}
	item.UpdatedAt = s.now()
	if err := item.Validate(); err != nil {
		return Policy{}, err
	}
	if _, err := s.storage(ctx, item.StorageID); err != nil {
		return Policy{}, err
	}
	return item, s.Repository.SavePolicy(ctx, item)
}
func (s *Service) DeletePolicy(ctx context.Context, actor hosts.User, id string, confirm bool) error {
	if !actorCanWrite(actor) {
		return ErrRestoreNotAllowed
	}
	if !confirm {
		return ErrConfirmation
	}
	item, err := s.Repository.GetPolicy(ctx, id)
	if err != nil {
		return err
	}
	if err := s.authorizeSource(actor, item.Source); err != nil {
		return err
	}
	artifacts, err := s.listAllArtifacts(ctx, ArtifactFilter{})
	if err != nil {
		return err
	}
	for _, item := range artifacts {
		if item.PolicyID == id {
			return ErrConflict
		}
	}
	return s.Repository.DeletePolicy(ctx, id)
}
func (s *Service) ListStorage(ctx context.Context) ([]Storage, error) {
	return s.listStorage(ctx, nil)
}

// ListStorageForActor keeps storage metadata visible while calculating
// artifact counts only from resources the actor can access. The storage root
// itself is intentionally never returned by the API mapper.
func (s *Service) ListStorageForActor(ctx context.Context, actor hosts.User) ([]Storage, error) {
	return s.listStorage(ctx, &actor)
}

func (s *Service) listStorage(ctx context.Context, actor *hosts.User) ([]Storage, error) {
	if s == nil || s.Repository == nil {
		return nil, ErrUnavailable
	}
	items, err := s.Repository.ListStorage(ctx)
	if err != nil {
		return nil, err
	}
	var artifacts []Artifact
	if actor == nil {
		artifacts, _ = s.listAllArtifacts(ctx, ArtifactFilter{})
	} else {
		var listErr error
		artifacts, listErr = s.ListArtifactsForActor(ctx, *actor, ArtifactFilter{Limit: -1})
		if listErr != nil {
			return nil, listErr
		}
	}
	for i := range items {
		dedup := false
		for _, item := range artifacts {
			if item.StorageID == items[i].ID {
				items[i].ArtifactCount++
				if item.Format == dedupFormat {
					dedup = true
					items[i].DedupLogicalBytes += item.Size
				} else {
					items[i].UsedBytes += item.Size
				}
			}
		}
		if dedup {
			items[i].DedupBytes = dedupUsage(items[i].Root)
			items[i].UsedBytes += items[i].DedupBytes
		}
		items[i].Writable = storageWritable(items[i].Root)
		if free, known := storageFreeBytes(items[i].Root); known {
			items[i].FreeBytes = free
		} else {
			items[i].FreeBytes = -1
		}
	}
	return items, nil
}
func (s *Service) GetRestoreJob(ctx context.Context, id string) (RestoreJob, error) {
	return s.Repository.GetRestoreJob(ctx, id)
}

func storageWritable(root string) bool {
	if strings.TrimSpace(root) == "" {
		return false
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return false
	}
	// Every request owns its probe: list/preflight requests overlap, and an
	// interrupted historical fixed-name probe must not block usable storage.
	file, err := os.CreateTemp(root, ".v88-write-probe-*")
	if err != nil {
		return false
	}
	closeErr := file.Close()
	removeErr := os.Remove(file.Name())
	return closeErr == nil && removeErr == nil
}
func actorCanRead(actor hosts.User) bool { return strings.TrimSpace(actor.ID) != "" }
func actorCanWrite(actor hosts.User) bool {
	return actorCanRead(actor) && (actor.Role == "admin" || actor.Role == "owner")
}
func safeError(err error) string {
	if err == nil {
		return ""
	}
	value := strings.TrimSpace(err.Error())
	// Errors are persisted and returned by task/recovery APIs. Do not expose
	// credentials or authorization material that an executor may include in a
	// provider/command error.
	lower := strings.ToLower(value)
	for _, marker := range []string{"password=", "passwd=", "token=", "secret=", "api_key=", "apikey=", "authorization:", "bearer ", "private key"} {
		if strings.Contains(lower, marker) {
			return "执行失败，敏感错误详情已隐藏"
		}
	}
	if len(value) > 240 {
		value = value[:240]
	}
	return value
}

// verifyNewArtifact checks a freshly written archive against the SHA-256 just
// computed for it (BK-02). Daily archives used to stay "not verified" until
// someone pressed verify, and a restore needs a verified archive, so a
// damaged file was only found when it was needed. Reading the local file
// once is cheap next to writing it.
func (s *Service) verifyNewArtifact(id string) (Artifact, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	item, err := s.Repository.GetArtifact(ctx, id)
	if err != nil || item.State != ArtifactSucceeded || item.Verification == VerificationVerified || item.Checksum == "" {
		return Artifact{}, false
	}
	if verifyErr := verifyArtifactContext(ctx, item.Path, item.Checksum, item.Format); verifyErr != nil {
		log.Printf("backup %s: verification after writing failed: %v", id, verifyErr)
		item.Verification = VerificationFailed
	} else {
		item.Verification = VerificationVerified
	}
	if err := s.Repository.SaveArtifact(ctx, item); err != nil {
		return Artifact{}, false
	}
	return item, true
}
