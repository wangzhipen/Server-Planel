package backupcenter

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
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
