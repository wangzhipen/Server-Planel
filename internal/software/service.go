package software

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/google/uuid"
)

var (
	ErrInvalidTask        = errors.New("software task is invalid")
	ErrUnavailable        = errors.New("software deployment is unavailable")
	ErrVerificationFailed = errors.New("software postcondition verification failed")
)

type HostReader interface {
	AuthorizeHost(hosts.User, string) (hosts.Host, error)
}

// Executor is the only seam allowed to perform a deployment. Implementations
// must use a fixed, catalog-derived command or a purpose-bound Agent request.
type Executor interface {
	Execute(context.Context, hosts.User, hosts.Host, Task, func(string, string) error) error
}

type CapabilityValidator interface {
	Validate(hosts.Host, string, string, string) error
}

type LiveCapabilityValidator interface {
	Preflight(context.Context, hosts.User, hosts.Host, string, string, string) error
}

// PlatformFactsResolver performs a bounded, read-only probe after host access
// has been authorized. It supplies missing distro/version/architecture facts
// without trusting browser-provided platform metadata.
type PlatformFactsResolver interface {
	ResolvePlatform(context.Context, hosts.User, hosts.Host) (Platform, error)
}

type Service struct {
	Hosts    HostReader
	Store    Store
	Executor Executor
	Now      func() time.Time
	Timeout  time.Duration
	// TaskCenter is the authoritative durable lifecycle. software_tasks keeps
	// operation checkpoints and catalog-specific evidence only; it must never
	// be presented as an independent success state.
	TaskCenter *taskcenter.Service
	Audit      audit.Recorder
	// Market runs software-market tasks (software "market:<id>").
	Market MarketExecutor

	mu      sync.Mutex
	running map[string]context.CancelFunc
	OnLog   func(context.Context, Task, string, string)
}

// Preflight is the server-owned availability check shown before a deployment
// is created. It performs the same HostAccess, target and executor capability
// checks as Create, but does not persist a task or contact the target host.
type Preflight struct {
	HostID         string                `json:"hostId"`
	ConnectionMode string                `json:"connectionMode"`
	OS             string                `json:"os"`
	Available      bool                  `json:"available"`
	Status         Availability          `json:"status"`
	Reason         string                `json:"reason,omitempty"`
	ErrorCode      string                `json:"errorCode,omitempty"`
	NetworkMode    string                `json:"networkMode,omitempty"`
	Checks         []CompatibilityCheck  `json:"checks,omitempty"`
	Dependencies   *DependencyResolution `json:"dependencies,omitempty"`
	Software       []string              `json:"software"`
}

// BundleDeployment is a submitted allowlisted plan. The child tasks remain
// the durable source of progress, logs, cancellation and restart recovery.
type BundleDeployment struct {
	Plan  Plan   `json:"plan"`
	Tasks []Task `json:"tasks"`
}

func NewService(hosts HostReader, store Store, executor Executor) *Service {
	return &Service{Hosts: hosts, Store: store, Executor: executor, Now: time.Now, Timeout: 30 * time.Minute, running: map[string]context.CancelFunc{}}
}

func (s *Service) Catalog() []Software                              { return ListCatalog() }
func (s *Service) SearchCatalog(filter CatalogFilter) CatalogResult { return SearchCatalog(filter) }
func (s *Service) Bundles() []Bundle                                { return ListBundles() }
func (s *Service) Blueprints() []Blueprint                          { return ListBlueprints() }

// Compatibility is the read-only resolver shared by the React market and AI
// software tools. It applies host authorization before exposing platform or
// version metadata so a caller cannot probe an unrelated host.
func (s *Service) Compatibility(ctx context.Context, user hosts.User, hostID, softwareID, version string) (Compatibility, error) {
	if s == nil || s.Hosts == nil {
		return Compatibility{}, ErrUnavailable
	}
	host, err := s.Hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return Compatibility{}, hosts.ErrDenied
	}
	platform, err := s.resolvePlatform(ctx, user, host)
	if err != nil {
		return Compatibility{}, err
	}
	return ResolveCompatibilityOnPlatform(host, strings.TrimSpace(softwareID), strings.TrimSpace(version), platform)
}

func (s *Service) resolvePlatform(ctx context.Context, user hosts.User, host hosts.Host) (Platform, error) {
	if resolver, ok := s.Executor.(PlatformFactsResolver); ok && resolver != nil {
		return resolver.ResolvePlatform(ctx, user, host)
	}
	return DetectPlatform(host), nil
}

func (s *Service) Plan(bundleID, version string, componentVersions map[string]string, targetDir string) (Plan, error) {
	return BuildBundlePlan(bundleID, version, componentVersions, targetDir)
}

func (s *Service) Preflight(ctx context.Context, user hosts.User, hostID, targetDir string, requested ...string) (Preflight, error) {
	if s == nil || s.Hosts == nil || s.Store == nil {
		return Preflight{}, ErrUnavailable
	}
	host, err := s.Hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return Preflight{}, hosts.ErrDenied
	}
	result := Preflight{HostID: host.ID, ConnectionMode: host.ConnectionMode, OS: host.OS, Status: AvailabilityBlocked, NetworkMode: "ONLINE"}
	if !host.Enabled {
		result.Reason = "target host is disabled"
		result.ErrorCode = "HOST_DISABLED"
		return result, nil
	}
	targetDir, err = ValidateTargetDir(targetDir)
	if err != nil {
		return Preflight{}, err
	}
	if targetDir != DefaultTargetDir {
		result.Reason = "target directory is unsupported"
		result.ErrorCode = "TARGET_UNSUPPORTED"
		return result, nil
	}
	if len(requested) > 0 && strings.TrimSpace(requested[0]) != "" {
		item, found := GetSoftware(requested[0])
		if !found {
			return Preflight{}, ErrUnsupportedSoftware
		}
		version := item.DefaultVersion
		if len(requested) > 1 && strings.TrimSpace(requested[1]) != "" {
			version = strings.TrimSpace(requested[1])
		}
		validVersion := false
		for _, candidate := range item.Versions {
			if candidate == version {
				validVersion = true
				break
			}
		}
		if !validVersion {
			return Preflight{}, ErrInvalidVersion
		}
		result.Software = []string{item.ID}
		if validator, ok := s.Executor.(CapabilityValidator); !ok || validator.Validate(host, item.ID, version, targetDir) != nil {
			result.Reason = "selected software capability is unavailable"
			return result, nil
		}
		if live, ok := s.Executor.(LiveCapabilityValidator); ok {
			if liveErr := live.Preflight(ctx, user, host, item.ID, version, targetDir); liveErr != nil {
				result.Reason = liveErr.Error()
				return result, nil
			}
		}
		platform, platformErr := s.resolvePlatform(ctx, user, host)
		if platformErr != nil {
			result.Reason = "unable to verify the target operating system and architecture"
			result.ErrorCode = "PLATFORM_DETECTION_FAILED"
			return result, nil
		}
		if platform.Architecture != "unknown" && platform.PackageManager != "unknown" {
			compatibility, compatibilityErr := ResolveCompatibilityOnPlatform(host, item.ID, version, platform)
			if compatibilityErr != nil {
				return Preflight{}, compatibilityErr
			}
			result.Status, result.Checks, result.Reason = compatibility.Status, compatibility.Checks, compatibility.Reason
			result.NetworkMode = compatibility.NetworkMode
			if compatibility.Status != AvailabilityInstallable {
				result.ErrorCode = availabilityErrorCode(compatibility.Status)
				return result, nil
			}
			resolution, dependencyErr := DefaultDependencyGraph().Resolve(item.ID, version, nil)
			result.Dependencies = &resolution
			if dependencyErr != nil {
				result.Available = false
				result.Status = AvailabilityBlocked
				result.ErrorCode = dependencyErrorCode(dependencyErr)
				result.Reason = dependencyErr.Error()
				return result, nil
			}
		}
		result.Available = true
		result.Status = AvailabilityInstallable
		return result, nil
	}
	validator, ok := s.Executor.(CapabilityValidator)
	if !ok || validator == nil {
		result.Reason = "software executor is unavailable"
		return result, nil
	}
	for _, item := range ListCatalog() {
		if validator.Validate(host, item.ID, "system", targetDir) == nil {
			result.Software = append(result.Software, item.ID)
		}
	}
	if len(result.Software) == 0 {
		result.Reason = "no supported software deployment capability"
		result.ErrorCode = "SOFTWARE_UNSUPPORTED"
		return result, nil
	}
	result.Available = true
	result.Status = AvailabilityInstallable
	return result, nil
}

func ResolveCompatibilityForHost(host hosts.Host, softwareID, version string) Compatibility {
	result, _ := ResolveCompatibility(host, softwareID, version)
	return result
}

func availabilityErrorCode(status Availability) string {
	switch status {
	case AvailabilityUnsupported:
		return "SOFTWARE_UNSUPPORTED"
	case AvailabilityBlocked:
		return "SOFTWARE_BLOCKED"
	case AvailabilityCatalogOnly:
		return "SOFTWARE_CATALOG_ONLY"
	default:
		return ""
	}
}

func dependencyErrorCode(err error) string {
	switch {
	case errors.Is(err, ErrDependencyCycle):
		return "DEPENDENCY_CYCLE"
	case errors.Is(err, ErrDependencyConflict):
		return "DEPENDENCY_CONFLICT"
	case errors.Is(err, ErrDependencyIncompatible):
		return "DEPENDENCY_VERIFY_FAILED"
	default:
		return "DEPENDENCY_MISSING"
	}
}

func (s *Service) Create(ctx context.Context, user hosts.User, hostID, operation, softwareID, version, targetDir string) (Task, error) {
	task, err := s.newTask(user, hostID, operation, softwareID, version, targetDir)
	if err != nil {
		return Task{}, err
	}
	return s.create(ctx, task)
}

// CreateWithID is used by Task Center retry reservations so the source task
// and the user-visible lifecycle task share one durable identity.
func (s *Service) CreateWithID(ctx context.Context, user hosts.User, hostID, operation, softwareID, version, targetDir, id string) (Task, error) {
	task, err := s.newTask(user, hostID, operation, softwareID, version, targetDir)
	if err != nil {
		return Task{}, err
	}
	task.ID = strings.TrimSpace(id)
	if task.ID == "" {
		return Task{}, ErrInvalidTask
	}
	return s.create(ctx, task)
}

func (s *Service) create(ctx context.Context, task Task) (Task, error) {
	if task.ID == "" {
		task.ID = uuid.NewString()
	}
	if err := s.createLifecycle(ctx, task); err != nil {
		return Task{}, err
	}
	created, err := s.Store.Create(ctx, task)
	if err != nil {
		s.failLifecycle(context.Background(), task, "软件任务记录创建失败")
	}
	return created, err
}

func (s *Service) createLifecycle(ctx context.Context, task Task) error {
	if s == nil || s.TaskCenter == nil {
		return nil
	}
	_, err := s.TaskCenter.Create(ctx, taskcenter.Task{ID: task.ID, UserID: task.UserID, Source: taskcenter.SourceSoftware, SourceID: task.ID, HostID: task.HostID, Name: taskName(task)})
	return err
}

func softwareLifecycleStatus(status Status) taskcenter.Status {
	switch status {
	case Running:
		return taskcenter.Running
	case Success:
		return taskcenter.Success
	case Failed:
		return taskcenter.Failed
	case Cancelled:
		return taskcenter.Cancelled
	default:
		return taskcenter.Queued
	}
}

func (s *Service) syncLifecycle(ctx context.Context, task Task) error {
	if s == nil || s.TaskCenter == nil {
		return nil
	}
	// Source state can advance while an older progress callback is waiting.
	// Read the durable source again on a bounded transition conflict; never
	// regress cancellation or convert an acknowledged cancellation to failed.
	for attempt := 0; attempt < 3; attempt++ {
		current, err := s.Store.Get(ctx, task.ID)
		if err != nil {
			return err
		}
		status := softwareLifecycleStatus(current.Status)
		if current.Status == Running && current.CancelRequested {
			status = taskcenter.Cancelling
		}
		if current.CancelRequested {
			central, err := s.TaskCenter.Get(ctx, current.UserID, "admin", current.ID)
			if err != nil {
				return err
			}
			if !central.Terminal() && !central.CancelRequested {
				if _, err = s.TaskCenter.RequestCancel(ctx, current.UserID, "admin", current.ID); err != nil {
					if errors.Is(err, taskcenter.ErrInvalidTransition) {
						continue
					}
					return err
				}
			}
			// Recovery may find the source already cancelled before intent was
			// mirrored. Preserve Task Center's required intermediate state.
			if status == taskcenter.Cancelled && central.Status == taskcenter.Running {
				if _, err = s.TaskCenter.UpdateFields(ctx, current.UserID, "admin", current.ID, taskcenter.Cancelling, current.Progress, current.Message, ""); err != nil {
					if errors.Is(err, taskcenter.ErrInvalidTransition) {
						continue
					}
					return err
				}
			}
		}
		_, err = s.TaskCenter.UpdateFields(ctx, current.UserID, "admin", current.ID, status, current.Progress, current.Message, current.ErrorMessage)
		if !errors.Is(err, taskcenter.ErrInvalidTransition) {
			return err
		}
	}
	return taskcenter.ErrInvalidTransition
}

func (s *Service) failLifecycle(ctx context.Context, task Task, message string) {
	if s == nil || s.TaskCenter == nil || task.ID == "" {
		return
	}
	_, _ = s.TaskCenter.UpdateFields(ctx, task.UserID, "admin", task.ID, taskcenter.Failed, task.Progress, message, message)
}

func (s *Service) newTask(user hosts.User, hostID, operation, softwareID, version, targetDir string) (Task, error) {
	if s == nil || s.Hosts == nil || s.Store == nil {
		return Task{}, ErrUnavailable
	}
	if IsMarketTask(softwareID) {
		return s.newMarketTask(user, hostID, operation, softwareID, version)
	}
	if operation != "install" && operation != "uninstall" && operation != "upgrade" && operation != "repair" {
		return Task{}, ErrInvalidTask
	}
	item, ok := GetSoftware(softwareID)
	if !ok {
		return Task{}, ErrUnsupportedSoftware
	}
	if !item.Installable {
		return Task{}, fmt.Errorf("%w: catalog entry is discovery-only", ErrUnsupportedSoftware)
	}
	if adapter, ok := PackageAdapterFor(item.ID); !ok || !containsString(adapter.Operations, operation) {
		return Task{}, fmt.Errorf("%w: operation %s is not supported", ErrUnsupportedSoftware, operation)
	}
	version = strings.TrimSpace(version)
	if version == "" {
		version = item.DefaultVersion
	}
	valid := false
	for _, candidate := range item.Versions {
		if candidate == version {
			valid = true
			break
		}
	}
	if !valid {
		return Task{}, ErrInvalidVersion
	}
	targetDir, err := ValidateTargetDir(targetDir)
	if err != nil {
		return Task{}, err
	}
	host, err := s.Hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return Task{}, hosts.ErrDenied
	}
	if err := hosts.RequireLevel(s.Hosts, user, hostID, requiredSoftwareLevel(operation)); err != nil {
		return Task{}, hosts.ErrDenied
	}
	if !host.Enabled || (strings.Contains(strings.ToLower(host.OS), "windows") && host.ConnectionMode != "agent") {
		return Task{}, fmt.Errorf("%w: target host software capability is unavailable", ErrUnavailable)
	}
	if targetDir != DefaultTargetDir {
		return Task{}, ErrUnsupportedTarget
	}
	if validator, ok := s.Executor.(CapabilityValidator); ok {
		if err := validator.Validate(host, item.ID, version, targetDir); err != nil {
			return Task{}, err
		}
	}
	return Task{UserID: user.ID, HostID: host.ID, HostName: host.Name, HostAddress: host.Address, Operation: operation, Software: item.ID, Version: version, TargetDir: targetDir, Status: Pending, Phase: "queued"}, nil
}

// DeployBundle submits the complete, allowlisted plan and then runs its child
// tasks in order. It deliberately reuses normal tasks so their logs, timeout,
// cancellation and restart-interruption behavior cannot diverge.
func (s *Service) DeployBundle(ctx context.Context, user hosts.User, hostID, bundleID, version string, componentVersions map[string]string, targetDir string) (BundleDeployment, error) {
	if s == nil || s.Store == nil || s.Executor == nil {
		return BundleDeployment{}, ErrUnavailable
	}
	plan, err := s.Plan(bundleID, version, componentVersions, targetDir)
	if err != nil {
		return BundleDeployment{}, err
	}
	if len(plan.Steps) == 0 {
		return BundleDeployment{}, ErrUnsupportedSoftware
	}
	prepared := make([]Task, 0, len(plan.Steps))
	for _, step := range plan.Steps {
		task, taskErr := s.newTask(user, hostID, step.Action, step.Software, step.Version, plan.TargetDir)
		if taskErr != nil {
			return BundleDeployment{}, taskErr
		}
		task.ID = uuid.NewString()
		if err := s.createLifecycle(ctx, task); err != nil {
			return BundleDeployment{}, err
		}
		prepared = append(prepared, task)
	}
	batch, ok := s.Store.(BatchCreator)
	if !ok {
		return BundleDeployment{}, ErrUnavailable
	}
	created, createErr := batch.CreateBatch(ctx, prepared)
	if createErr != nil {
		for _, task := range prepared {
			s.failLifecycle(context.Background(), task, "软件任务记录创建失败")
		}
		return BundleDeployment{}, createErr
	}
	deployment := BundleDeployment{Plan: plan, Tasks: created}
	go s.executeBundle(context.Background(), user, deployment.Tasks)
	return deployment, nil
}

func (s *Service) executeBundle(parent context.Context, user hosts.User, tasks []Task) {
	for index, queued := range tasks {
		if err := s.executeBundleTask(parent, user, queued); err != nil {
			s.cancelPendingBundleTasks(tasks[index+1:])
			return
		}
		finished, readErr := s.Store.Get(context.Background(), queued.ID)
		if readErr != nil || finished.Status != Success {
			s.cancelPendingBundleTasks(tasks[index+1:])
			return
		}
	}
}

func (s *Service) executeBundleTask(parent context.Context, user hosts.User, task Task) error {
	ctx, cleanup := s.registerExecution(parent, task.ID)
	defer cleanup()
	running, err := s.Store.MarkRunning(context.Background(), task.ID, s.now())
	if err != nil {
		return err
	}
	s.executeWithContext(ctx, user, running)
	return nil
}

func (s *Service) cancelPendingBundleTasks(tasks []Task) {
	for _, task := range tasks {
		_, _, _ = s.Store.Cancel(context.Background(), task.ID, s.now())
	}
}

func (s *Service) List(ctx context.Context, user hosts.User, filter Filter) ([]Task, int, error) {
	if s == nil || s.Store == nil {
		return nil, 0, ErrUnavailable
	}
	if user.Role != "admin" {
		filter.UserID = user.ID
	}
	if user.Role != "admin" && filter.HostID != "" {
		if s.Hosts == nil {
			return nil, 0, hosts.ErrDenied
		}
		if _, err := s.Hosts.AuthorizeHost(user, filter.HostID); err != nil {
			return nil, 0, hosts.ErrDenied
		}
	}
	return s.Store.List(ctx, filter)
}

func (s *Service) Get(ctx context.Context, user hosts.User, id string) (Task, error) {
	if s == nil || s.Store == nil {
		return Task{}, ErrUnavailable
	}
	task, err := s.Store.Get(ctx, id)
	if err != nil {
		return Task{}, err
	}
	if user.Role != "admin" && task.UserID != user.ID {
		return Task{}, hosts.ErrDenied
	}
	if s.Hosts != nil {
		if _, err := s.Hosts.AuthorizeHost(user, task.HostID); err != nil {
			return Task{}, hosts.ErrDenied
		}
	}
	return task, nil
}

// Logs returns task logs only after applying the same ownership and host
// authorization checks as every other task read. Keeping this in the service
// prevents transport handlers from reaching into the repository directly.
func (s *Service) Logs(ctx context.Context, user hosts.User, id string, after, limit int) (Task, []Log, error) {
	task, err := s.Get(ctx, user, id)
	if err != nil {
		return Task{}, nil, err
	}
	if s.Store == nil {
		return Task{}, nil, ErrUnavailable
	}
	logs, err := s.Store.Logs(ctx, task.ID, after, limit)
	if err != nil {
		return Task{}, nil, err
	}
	return task, logs, nil
}

// Events is the service boundary for lifecycle events and applies ownership
// checks before reading the durable event stream.
func (s *Service) Events(ctx context.Context, user hosts.User, id string) (Task, []Event, error) {
	task, err := s.Get(ctx, user, id)
	if err != nil {
		return Task{}, nil, err
	}
	if s.Store == nil {
		return Task{}, nil, ErrUnavailable
	}
	events, err := s.Store.Events(ctx, task.ID)
	if err != nil {
		return Task{}, nil, err
	}
	return task, events, nil
}

func (s *Service) Cancel(ctx context.Context, user hosts.User, id string) (Task, bool, error) {
	task, err := s.Get(ctx, user, id)
	if err != nil {
		return Task{}, false, err
	}
	task, running, err := s.Store.Cancel(ctx, task.ID, s.now())
	if err == nil {
		err = s.syncLifecycle(ctx, task)
	}
	if task.CancelRequested && running {
		s.mu.Lock()
		if stop := s.running[id]; stop != nil {
			stop()
		}
		s.mu.Unlock()
	}
	return task, running, err
}

func requiredSoftwareLevel(operation string) hosts.Level {
	if strings.EqualFold(strings.TrimSpace(operation), "uninstall") {
		return hosts.LevelManage
	}
	return hosts.LevelOperate
}

func (s *Service) Start(ctx context.Context, user hosts.User, id string) error {
	if s == nil || s.Hosts == nil || s.Store == nil || s.Executor == nil {
		return ErrUnavailable
	}
	task, err := s.Get(ctx, user, id)
	if err != nil {
		return err
	}
	if err := hosts.RequireLevel(s.Hosts, user, task.HostID, requiredSoftwareLevel(task.Operation)); err != nil {
		return hosts.ErrDenied
	}
	if task.Status != Pending {
		return ErrInvalidTransition
	}
	worker, cleanup := s.registerExecution(context.Background(), id)
	task, err = s.Store.MarkRunning(ctx, id, s.now())
	if err != nil {
		cleanup()
		return err
	}
	if err := s.syncLifecycle(ctx, task); err != nil {
		_, _ = s.Store.Finish(context.Background(), task.ID, Failed, "lifecycle", "TASK_LIFECYCLE_SYNC", "任务中心状态同步失败", "软件部署未完成", nil, s.now())
		s.failLifecycle(context.Background(), task, "任务中心状态同步失败")
		cleanup()
		return err
	}
	go func() {
		defer cleanup()
		s.executeWithContext(worker, user, task)
	}()
	return nil
}

func (s *Service) registerExecution(parent context.Context, taskID string) (context.Context, func()) {
	ctx, cancel := s.executionContext(parent)
	s.mu.Lock()
	s.running[taskID] = cancel
	s.mu.Unlock()
	return ctx, func() {
		cancel()
		s.mu.Lock()
		delete(s.running, taskID)
		s.mu.Unlock()
	}
}

func (s *Service) executionContext(parent context.Context) (context.Context, context.CancelFunc) {
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Minute
	}
	return context.WithTimeout(parent, timeout)
}

func (s *Service) recordAudit(task Task, outcome, message string) {
	if s == nil || s.Audit == nil {
		return
	}
	action := "software." + strings.ToLower(strings.TrimSpace(task.Operation))
	if action == "software." {
		action = "software.task"
	}
	audit.RecordBestEffort(context.Background(), s.Audit, audit.Event{UserID: task.UserID, Role: "admin", Action: action, HostID: task.HostID, Target: task.ID, Outcome: outcome, Message: message})
}

func (s *Service) executeWithContext(ctx context.Context, user hosts.User, task Task) {
	var host hosts.Host
	var summary string
	err := ErrUnavailable
	if s.Hosts != nil {
		host, err = s.Hosts.AuthorizeHost(user, task.HostID)
		if err == nil {
			err = hosts.RequireLevel(s.Hosts, user, task.HostID, requiredSoftwareLevel(task.Operation))
		}
	}
	if err == nil {
		var progressed Task
		// A resumed task keeps the stage it had reached.
		if _, resuming := marketResume(ctx); !resuming {
			progressed, err = s.Store.UpdateProgress(context.Background(), task.ID, string(StagePreflight), 10, s.now())
			if err == nil {
				err = s.syncLifecycle(context.Background(), progressed)
			}
		}
		if err == nil {
			var logErr error
			phase := string(StagePreflight)
			ctx = withArtifactProgress(ctx, func(progress artifactProgress) error {
				if logErr != nil {
					return logErr
				}
				if progress.Stage != phase {
					updated, updateErr := s.Store.UpdateProgress(context.Background(), task.ID, progress.Stage, 0, s.now())
					if updateErr != nil {
						return updateErr
					}
					if updateErr = s.syncLifecycle(context.Background(), updated); updateErr != nil {
						return updateErr
					}
					phase = progress.Stage
				}
				payload, marshalErr := json.Marshal(progress)
				if marshalErr != nil {
					return marshalErr
				}
				logErr = s.Store.AppendLog(context.Background(), task.ID, "progress", string(payload), s.now())
				if logErr == nil && s.OnLog != nil {
					s.OnLog(context.Background(), task, "progress", string(payload))
				}
				return logErr
			})
			appendLog := func(stream, message string) error {
				if logErr != nil {
					return logErr
				}
				message = redact(message)
				logErr = s.Store.AppendLog(context.Background(), task.ID, stream, message, s.now())
				if logErr == nil && s.OnLog != nil {
					s.OnLog(context.Background(), task, stream, message)
				}
				return logErr
			}
			if IsMarketTask(task.Software) {
				summary, err = s.executeMarket(ctx, user, host, task, appendLog)
			} else {
				err = s.Executor.Execute(ctx, user, host, task, appendLog)
			}
			if err == nil && logErr != nil {
				err = logErr
			}
			if err == nil {
				progressed, err = s.Store.UpdateProgress(context.Background(), task.ID, string(StageVerifyingRuntime), 90, s.now())
				if err == nil {
					err = s.syncLifecycle(context.Background(), progressed)
				}
			}
			if err == nil {
				// Router/Direct/Agent executors expose server-observed inventory.
				// Require that observation before recording a lifecycle task as
				// successful; test executors without inventory retain their prior
				// contract and are still useful for unit-level task semantics.
				if _, inventoryCapable := s.Executor.(InventoryExecutor); inventoryCapable && !IsMarketTask(task.Software) {
					_, err = s.Verify(ctx, user, task.HostID, task.Software, task.Version, task.Operation)
				}
			}
		}
	}
	if err != nil {
		message := redact(err.Error())
		status, phase, code := Failed, "failed", "DEPLOYMENT_FAILED"
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			phase, code, message = "timeout", "TASK_TIMEOUT", "软件部署超时"
		} else if errors.Is(err, context.Canceled) {
			if current, readErr := s.Store.Get(context.Background(), task.ID); readErr == nil && current.CancelRequested {
				status, phase, code, message = Cancelled, "cancelled", "TASK_CANCELLED", "软件部署已取消"
			}
		}
		if finished, finishErr := s.Store.Finish(context.Background(), task.ID, status, phase, code, message, "软件部署未完成", nil, s.now()); finishErr != nil {
			// The task remains running when the terminal state cannot be persisted;
			// startup recovery will mark it interrupted instead of claiming success.
			s.recordAudit(task, "failed", "软件任务终态持久化失败")
			return
		} else if syncErr := s.syncLifecycle(context.Background(), finished); syncErr != nil {
			s.failLifecycle(context.Background(), finished, "任务中心状态同步失败")
			s.recordAudit(task, "failed", "任务中心状态同步失败")
		} else {
			s.recordAudit(task, string(status), message)
		}
		return
	}
	doneMessage := "软件部署与验证完成"
	if summary != "" {
		doneMessage = summary
	}
	if finished, finishErr := s.Store.Finish(context.Background(), task.ID, Success, "completed", "", "", doneMessage, nil, s.now()); finishErr != nil {
		s.recordAudit(task, "failed", "软件任务终态持久化失败")
		return
	} else if syncErr := s.syncLifecycle(context.Background(), finished); syncErr != nil {
		s.failLifecycle(context.Background(), finished, "任务中心状态同步失败")
		s.recordAudit(task, "failed", "任务中心状态同步失败")
	} else {
		s.recordAudit(task, "success", doneMessage)
	}
}

// RecoverInterrupted runs once at startup. Market tasks whose host job may
// still be running are taken over again; every other running task is marked
// interrupted because its remote state cannot be confirmed.
func (s *Service) RecoverInterrupted(ctx context.Context) (int, error) {
	if s == nil || s.Store == nil {
		return 0, ErrUnavailable
	}
	var running []Task
	for offset := 0; ; offset += 100 {
		items, total, err := s.Store.List(ctx, Filter{Status: Running, Limit: 100, Offset: offset})
		if err != nil {
			return 0, err
		}
		running = append(running, items...)
		if offset+len(items) >= total || len(items) == 0 {
			break
		}
	}
	resumed := s.resumeMarketTasks(ctx, running)
	if len(resumed) == 0 {
		return s.Store.RecoverInterrupted(ctx, s.now())
	}
	count := 0
	for _, task := range running {
		if resumed[task.ID] {
			continue
		}
		finished, err := s.Store.Finish(ctx, task.ID, Failed, "interrupted", "TASK_INTERRUPTED", "服务进程重启，无法确认远程最终状态", "任务已标记为中断", nil, s.now())
		if err != nil {
			return count, err
		}
		_ = s.syncLifecycle(ctx, finished)
		count++
	}
	return count, nil
}

// ReconcileLifecycle imports the durable checkpoints created before Task
// Center became mandatory.  It is a compatibility migration, not a second
// runtime state machine: every record is written through Task Center's
// guarded state transitions and is safe to rerun on startup.
func (s *Service) ReconcileLifecycle(ctx context.Context) error {
	if s == nil || s.Store == nil || s.TaskCenter == nil {
		return nil
	}
	for offset := 0; ; offset += 100 {
		items, total, err := s.Store.List(ctx, Filter{Limit: 100, Offset: offset})
		if err != nil {
			return err
		}
		for _, item := range items {
			if err := s.createLifecycle(ctx, item); err != nil {
				return err
			}
			if _, err := s.TaskCenter.SyncMirror(ctx, taskcenter.Task{ID: item.ID, UserID: item.UserID, Source: taskcenter.SourceSoftware, SourceID: item.ID, HostID: item.HostID, Name: taskName(item), Status: softwareLifecycleStatus(item.Status), Progress: item.Progress, Message: item.Message, ErrorMessage: item.ErrorMessage}); err != nil {
				return err
			}
		}
		if offset+len(items) >= total || len(items) == 0 {
			return nil
		}
	}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// redact masks secret values in a log line and keeps the rest of it.
func redact(value string) string {
	value = audit.Redact(strings.ReplaceAll(value, "\r", ""))
	if len(value) > 16<<10 {
		return value[:16<<10]
	}
	return value
}
