package deployment

import (
	"context"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	pluginregistry "github.com/dapenginfo/server-panel-v4/internal/plugin"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

var (
	ErrPermissionDenied      = errors.New("deployment permission denied")
	ErrUnavailable           = errors.New("deployment runtime is unavailable")
	ErrConfirmation          = errors.New("deployment confirmation is required")
	ErrPluginDisabled        = errors.New("deployment plugin is disabled")
	ErrTaskConflict          = errors.New("deployment task changed concurrently")
	ErrConnectionModeChanged = errors.New("deployment host connection mode changed")
)

type HostReader interface {
	AuthorizeHost(hosts.User, string) (hosts.Host, error)
}

type PluginReader interface {
	Get(context.Context, string) (pluginregistry.Plugin, error)
}

// PreStateCapturer is an optional capability implemented by the real Agent
// executor. It is intentionally optional so legacy test executors and V7
// integrations remain source-compatible.
type PreStateCapturer interface {
	CapturePreState(context.Context, hosts.User, hosts.Host, Manifest, string) (PreState, error)
}

type StepAwareExecutor interface {
	InstallWithSteps(context.Context, hosts.User, hosts.Host, Manifest, string, func(string, string) error, func(AppliedStep) error) error
}

type StructuredRollbackExecutor interface {
	RollbackSteps(context.Context, hosts.User, hosts.Host, Task, func(string, string) error, func(RollbackStep) error) error
}

type Service struct {
	Hosts         HostReader
	Plugins       PluginReader
	Store         Store
	Detector      EnvironmentDetector
	Prerequisites DeploymentPrerequisiteResolver
	Executor      Executor
	Audit         audit.Recorder
	Tasks         *taskcenter.Service
	Now           func() time.Time
	mu            sync.Mutex
	running       map[string]context.CancelFunc
	cancelled     map[string]bool
}

func (s *Service) SetTaskCenter(tasks *taskcenter.Service) { s.Tasks = tasks }

func NewService(hostsReader HostReader, plugins PluginReader, store Store, detector EnvironmentDetector, executor Executor, recorder audit.Recorder) *Service {
	return &Service{Hosts: hostsReader, Plugins: plugins, Store: store, Detector: detector, Executor: executor, Audit: recorder, Now: time.Now, running: map[string]context.CancelFunc{}, cancelled: map[string]bool{}}
}

func (s *Service) Catalog() []Manifest { return Catalog() }

func (s *Service) Plan(ctx context.Context, actor hosts.User, deploymentID, hostID string) (Manifest, Environment, PrerequisiteResult, []string, []string, error) {
	manifest, err := s.manifest(deploymentID)
	if err != nil {
		return Manifest{}, Environment{}, PrerequisiteResult{}, nil, nil, err
	}
	host, err := s.authorizeHost(actor, hostID)
	if err != nil {
		return Manifest{}, Environment{}, PrerequisiteResult{}, nil, nil, err
	}
	if err := s.requirePlugin(ctx); err != nil {
		return Manifest{}, Environment{}, PrerequisiteResult{}, nil, nil, err
	}
	if s.Detector == nil {
		return Manifest{}, Environment{}, PrerequisiteResult{}, nil, nil, ErrUnavailable
	}
	env, err := s.Detector.Detect(ctx, actor, host)
	if err != nil {
		return Manifest{}, Environment{}, PrerequisiteResult{}, nil, nil, err
	}
	prerequisites := s.Prerequisites.Resolve(manifest, env)
	steps := []string{"检查授权主机连接和环境能力", "解析部署前置依赖"}
	warnings := []string{}
	if manifest.Install.Mode == "native-package" {
		steps = append(steps, "通过授权主机连接安装受控软件包", "执行服务健康检查")
	} else {
		steps = append(steps, "通过授权主机连接启动 Docker Compose", "执行 Docker 健康检查")
	}
	if !compatible(manifest, env) {
		warnings = append(warnings, "当前主机环境不满足该部署的声明式要求")
	}
	if !prerequisites.Available {
		if len(prerequisites.Installable) > 0 {
			warnings = append(warnings, "当前服务器未安装 Docker Compose，可安装兼容版本后继续")
		} else if prerequisites.Reason != "" {
			warnings = append(warnings, prerequisites.Reason)
		}
	}
	if env.PackageManager == "unknown" {
		warnings = append(warnings, "未识别包管理器，执行前需要确认主机连接能力")
	}
	s.record(ctx, actor, "deployment.plan", manifest.ID, "success")
	return manifest, env, prerequisites, steps, warnings, nil
}

func (s *Service) Create(ctx context.Context, actor hosts.User, deploymentID, hostID string, confirm bool) (Task, error) {
	return s.create(ctx, actor, deploymentID, hostID, "", confirm)
}

// CreateApplication creates a normal Deployment Engine task while retaining
// an opaque application-instance reference. The reference is metadata only;
// secrets and rendered Compose content never enter the task store.
func (s *Service) CreateApplication(ctx context.Context, actor hosts.User, deploymentID, hostID, applicationInstanceID string, confirm bool) (Task, error) {
	if applicationInstanceID != "" && !safeDeploymentIdentifier(applicationInstanceID) {
		return Task{}, ErrInvalidTask
	}
	return s.create(ctx, actor, deploymentID, hostID, applicationInstanceID, confirm)
}

// CreateApplicationReserved lets the application journal persist a task ID
// before creation. Retrying this exact owner/instance/deployment is idempotent.
func (s *Service) CreateApplicationReserved(ctx context.Context, actor hosts.User, deploymentID, hostID, instanceID, taskID string, confirm bool) (Task, error) {
	if !isAdmin(actor) || !confirm || !safeDeploymentIdentifier(instanceID) {
		return Task{}, ErrPermissionDenied
	}
	if _, err := uuid.Parse(taskID); err != nil {
		return Task{}, ErrInvalidTask
	}
	if previous, err := s.Get(ctx, actor, taskID); err == nil {
		if previous.UserID != actor.ID || previous.HostID != hostID || previous.ApplicationInstanceID != instanceID || previous.DeploymentID != deploymentID {
			return Task{}, ErrPermissionDenied
		}
		return previous, s.mirrorTask(ctx, previous)
	} else if !errors.Is(err, ErrTaskNotFound) {
		return Task{}, err
	}
	return s.create(ctx, actor, deploymentID, hostID, instanceID, confirm, taskID)
}

func (s *Service) create(ctx context.Context, actor hosts.User, deploymentID, hostID, applicationInstanceID string, confirm bool, reservedID ...string) (Task, error) {
	if !isAdmin(actor) {
		s.record(ctx, actor, "deployment.create", hostID, "failed")
		return Task{}, ErrPermissionDenied
	}
	if !confirm {
		return Task{}, ErrConfirmation
	}
	manifest, err := s.manifest(deploymentID)
	if err != nil {
		return Task{}, err
	}
	if err = s.requirePlugin(ctx); err != nil {
		return Task{}, err
	}
	host, err := s.authorizeHost(actor, hostID)
	if err != nil {
		return Task{}, err
	}
	connectionMode := strings.ToLower(strings.TrimSpace(host.ConnectionMode))
	if connectionMode != "agent" && connectionMode != "direct" {
		return Task{}, ErrUnsupportedMode
	}
	if s.Store == nil {
		return Task{}, ErrUnavailable
	}
	now := s.now()
	preState := initialPreState(manifest)
	preState.ConnectionMode = connectionMode
	task := Task{UserID: actor.ID, DeploymentID: manifest.ID, DeploymentName: manifest.Name, ApplicationInstanceID: applicationInstanceID, HostID: hostID, Manifest: manifest, Status: Pending, Phase: "queued", Progress: 0, RollbackAvailable: true, PreState: preState, RollbackSteps: rollbackPlan(manifest, ""), AppliedSteps: []AppliedStep{}, CreatedAt: now, UpdatedAt: now}
	if len(reservedID) > 0 {
		task.ID = reservedID[0]
	}
	created, err := s.Store.Create(ctx, task)
	if err == nil {
		if mirrorErr := s.mirrorTask(ctx, created); mirrorErr != nil {
			s.record(ctx, actor, "deployment.create", manifest.ID, "failed")
			return created, mirrorErr
		}
		s.record(ctx, actor, "deployment.create", manifest.ID, "success")
	}
	return created, err
}

func (s *Service) mirrorTask(ctx context.Context, item Task) error {
	if s == nil || s.Tasks == nil || item.ID == "" {
		return nil
	}
	status := taskcenter.Queued
	switch item.Status {
	case Checking, Installing, Deploying, HealthCheck, Rollback:
		status = taskcenter.Running
	case Completed:
		status = taskcenter.Success
	case Failed:
		status = taskcenter.Failed
	case Cancelled:
		status = taskcenter.Cancelled
	}
	_, err := s.Tasks.SyncMirror(ctx, taskcenter.Task{ID: item.ID, UserID: item.UserID, Source: taskcenter.SourceDeployment, SourceID: item.ID, HostID: item.HostID, Name: item.DeploymentName, Status: status, Progress: item.Progress, Attempt: item.Attempt, RetryOf: item.RetryOf, Message: item.Phase, ErrorMessage: item.Error})
	return err
}

func (s *Service) updateTask(ctx context.Context, task Task) (Task, error) {
	updated, err := s.Store.Update(ctx, task)
	if err == nil {
		if mirrorErr := s.mirrorTask(ctx, updated); mirrorErr != nil {
			return updated, mirrorErr
		}
	}
	return updated, err
}

func (s *Service) List(ctx context.Context, actor hosts.User) ([]Task, error) {
	if s == nil || s.Store == nil || s.Hosts == nil {
		return nil, ErrUnavailable
	}
	userID := actor.ID
	if isAdmin(actor) {
		userID = ""
	}
	items, err := s.Store.List(ctx, userID, "")
	if err != nil {
		return nil, err
	}
	return s.filterHostAccess(items, actor), nil
}

func (s *Service) Get(ctx context.Context, actor hosts.User, id string) (Task, error) {
	if s == nil || s.Store == nil {
		return Task{}, ErrUnavailable
	}
	task, err := s.Store.Get(ctx, id)
	if err != nil {
		return Task{}, err
	}
	if !isAdmin(actor) {
		if strings.TrimSpace(task.UserID) == "" || task.UserID != actor.ID {
			return Task{}, ErrPermissionDenied
		}
		if _, accessErr := s.authorizeHost(actor, task.HostID); accessErr != nil {
			return Task{}, ErrPermissionDenied
		}
	}
	return task, nil
}

func (s *Service) Logs(ctx context.Context, actor hosts.User, id string) ([]Log, error) {
	if _, err := s.Get(ctx, actor, id); err != nil {
		return nil, err
	}
	return s.Store.Logs(ctx, id)
}

func (s *Service) Start(ctx context.Context, actor hosts.User, id string) (Task, error) {
	if !isAdmin(actor) {
		return Task{}, ErrPermissionDenied
	}
	task, err := s.Get(ctx, actor, id)
	if err != nil {
		return Task{}, err
	}
	if task.Status != Pending {
		return Task{}, ErrInvalidTask
	}
	task.Status, task.Phase, task.Progress, task.RecoveryState, task.UpdatedAt = Checking, "checking", 5, RecoveryRecoverable, s.now()
	if updated, updateErr := s.updateTask(ctx, task); updateErr != nil {
		err = updateErr
		return Task{}, err
	} else {
		// Pass the store's returned version to the worker. The in-memory task
		// still carries the pre-transition CAS token otherwise, so the first
		// worker update would be rejected as a concurrent change.
		task = updated
	}
	s.record(ctx, actor, "deployment.start", task.DeploymentID, "success")
	workerContext, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	if s.running == nil {
		s.running = map[string]context.CancelFunc{}
	}
	if s.cancelled == nil {
		s.cancelled = map[string]bool{}
	}
	s.running[task.ID] = cancel
	s.cancelled[task.ID] = false
	s.mu.Unlock()
	go func() {
		defer s.clearExecution(task.ID)
		s.execute(workerContext, actor, task)
	}()
	return task, nil
}

func (s *Service) execute(ctx context.Context, actor hosts.User, task Task) {
	log := func(level, message string) error { return s.appendLog(ctx, task.ID, task.Phase, level, message) }
	if s.isCancelled(task.ID) {
		s.finishCancelled(actor, task, false)
		return
	}
	if s.Detector == nil || s.Executor == nil {
		s.fail(ctx, actor, task, errors.New("deployment executor is unavailable"))
		return
	}
	host, err := s.authorizeHost(actor, task.HostID)
	if err != nil {
		if s.isCancelled(task.ID) {
			s.finishCancelled(actor, task, false)
			return
		}
		s.fail(ctx, actor, task, err)
		return
	}
	if err = requireTaskConnectionMode(task, host); err != nil {
		s.fail(ctx, actor, task, err)
		return
	}
	expectedMode := strings.ToLower(strings.TrimSpace(task.PreState.ConnectionMode))
	if expectedMode == "" {
		expectedMode = "agent"
	}
	env, err := s.Detector.Detect(ctx, actor, host)
	if err != nil || !compatible(task.Manifest, env) {
		if s.isCancelled(task.ID) {
			s.finishCancelled(actor, task, false)
			return
		}
		if err == nil {
			err = errors.New("target environment does not satisfy deployment requirements")
		}
		s.fail(ctx, actor, task, err)
		return
	}
	_ = log("info", "环境检查通过："+env.OS+" / "+env.PackageManager)
	if capturer, ok := s.Executor.(PreStateCapturer); ok {
		preState, captureErr := capturer.CapturePreState(ctx, actor, host, task.Manifest, task.ID)
		if captureErr != nil {
			s.fail(ctx, actor, task, captureErr)
			return
		}
		preState.ConnectionMode = expectedMode
		task.PreState = sanitizePreState(preState)
		task.RollbackSteps = rollbackPlan(task.Manifest, task.ID)
		task.UpdatedAt = s.now()
		if updated, updateErr := s.updateTask(context.Background(), task); updateErr == nil {
			task = updated
		} else {
			s.fail(ctx, actor, task, updateErr)
			return
		}
	}
	composePrerequisite := task.Manifest.Install.Mode == "docker-compose" && !env.ComposeAvailable
	task.Status, task.Phase, task.Progress, task.UpdatedAt = Installing, "installing", 25, s.now()
	if updated, updateErr := s.updateTask(ctx, task); updateErr != nil {
		s.fail(ctx, actor, task, updateErr)
		return
	} else {
		task = updated
	}
	report := func(step AppliedStep) error {
		step.Status = StepApplied
		if step.Order < 1 {
			step.Order = len(task.AppliedSteps) + 1
		}
		step.ID = strings.TrimSpace(step.ID)
		if step.ID == "" {
			step.ID = fmt.Sprintf("applied-%d", step.Order)
		}
		task.AppliedSteps = append(task.AppliedSteps, step)
		task.RollbackAvailable = true
		task.RecoveryState = RecoveryRollbackRequired
		task.UpdatedAt = s.now()
		updated, updateErr := s.updateTask(context.Background(), task)
		if updateErr != nil {
			return updateErr
		}
		task = updated
		return nil
	}
	if stepExecutor, ok := s.Executor.(StepAwareExecutor); ok {
		err = stepExecutor.InstallWithSteps(ctx, actor, host, task.Manifest, task.ID, log, report)
	} else {
		err = s.Executor.Install(ctx, actor, host, task.Manifest, task.ID, log)
	}
	if err != nil {
		if composePrerequisite {
			s.record(ctx, actor, "prerequisite.install", task.DeploymentID, "failed")
		}
		if s.isCancelled(task.ID) {
			s.cancelAfterFailure(actor, task, host)
			return
		}
		s.rollbackAfterFailure(ctx, actor, task, host, err)
		return
	}
	if composePrerequisite {
		s.record(ctx, actor, "prerequisite.install", task.DeploymentID, "success")
	}
	if s.isCancelled(task.ID) {
		s.cancelAfterFailure(actor, task, host)
		return
	}
	task.Status, task.Phase, task.Progress, task.UpdatedAt = Deploying, "deploying", 70, s.now()
	if updated, updateErr := s.updateTask(ctx, task); updateErr != nil {
		s.fail(ctx, actor, task, updateErr)
		return
	} else {
		task = updated
	}
	task.Status, task.Phase, task.Progress, task.UpdatedAt = HealthCheck, "health_check", 85, s.now()
	if updated, updateErr := s.updateTask(ctx, task); updateErr != nil {
		s.fail(ctx, actor, task, updateErr)
		return
	} else {
		task = updated
	}
	if err = s.Executor.Health(ctx, actor, host, task.Manifest, task.ID, log); err != nil {
		if s.isCancelled(task.ID) {
			s.cancelAfterFailure(actor, task, host)
			return
		}
		s.rollbackAfterFailure(ctx, actor, task, host, err)
		return
	}
	if s.isCancelled(task.ID) {
		s.cancelAfterFailure(actor, task, host)
		return
	}
	task.Status, task.Phase, task.Progress, task.RollbackAvailable, task.RecoveryState, task.UpdatedAt = Completed, "completed", 100, false, "", s.now()
	if _, updateErr := s.updateTask(ctx, task); updateErr != nil {
		s.record(ctx, actor, "deployment.completed", task.DeploymentID, "failed")
		_ = s.appendLog(ctx, task.ID, task.Phase, "error", "部署完成状态保存失败")
		return
	}
	s.record(ctx, actor, "deployment.completed", task.DeploymentID, "success")
}

func (s *Service) Rollback(ctx context.Context, actor hosts.User, id string, confirm bool) (Task, error) {
	if !isAdmin(actor) {
		return Task{}, ErrPermissionDenied
	}
	if !confirm {
		return Task{}, ErrConfirmation
	}
	task, err := s.Get(ctx, actor, id)
	if err != nil {
		return Task{}, err
	}
	if task.Status != Failed && task.Status != Completed {
		return Task{}, ErrInvalidTask
	}
	host, err := s.authorizeHost(actor, task.HostID)
	if err != nil {
		return Task{}, err
	}
	if err = requireTaskConnectionMode(task, host); err != nil {
		return Task{}, err
	}
	task.Status, task.Phase, task.Progress, task.UpdatedAt = Rollback, "rollback", 90, s.now()
	if updated, updateErr := s.updateTask(ctx, task); updateErr != nil {
		return Task{}, updateErr
	} else {
		task = updated
	}
	rollbackErr := s.rollback(ctx, actor, host, &task, func(level, message string) error { return s.appendLog(ctx, task.ID, task.Phase, level, message) })
	if rollbackErr != nil {
		task.Error, task.RollbackAvailable = sanitizeError(rollbackErr.Error()), true
	} else {
		task.Error, task.RollbackAvailable = "", false
	}
	task.Status, task.Phase, task.Progress, task.UpdatedAt = Failed, "failed", 100, s.now()
	updated, updateErr := s.updateTask(ctx, task)
	if updateErr != nil {
		s.record(ctx, actor, "deployment.rollback", task.DeploymentID, "failed")
		return Task{}, updateErr
	}
	s.record(ctx, actor, "deployment.rollback", task.DeploymentID, outcome(rollbackErr))
	return updated, rollbackErr
}

func (s *Service) Retry(ctx context.Context, actor hosts.User, id string) (Task, error) {
	return s.retry(ctx, actor, id, "")
}

// RetryWithID lets the shared Task Center reserve the visible task identity
// before any deployment executor work starts. It keeps retries idempotent
// across panel processes while preserving the Deployment Engine state model.
func (s *Service) RetryWithID(ctx context.Context, actor hosts.User, id, reservedID string) (Task, error) {
	return s.retry(ctx, actor, id, reservedID)
}

func (s *Service) retry(ctx context.Context, actor hosts.User, id, reservedID string) (Task, error) {
	if !isAdmin(actor) {
		return Task{}, ErrPermissionDenied
	}
	previous, err := s.Get(ctx, actor, id)
	if err != nil {
		return Task{}, err
	}
	host, err := s.authorizeHost(actor, previous.HostID)
	if err != nil {
		return Task{}, err
	}
	if err = requireTaskConnectionMode(previous, host); err != nil {
		return Task{}, err
	}
	if previous.Status == Rollback || (previous.Status != Failed && previous.Status != Cancelled) {
		return Task{}, ErrInvalidTask
	}
	if s.Store == nil {
		return Task{}, ErrUnavailable
	}
	now := s.now()
	// Keep the durable task owner stable across an administrator-triggered retry.
	// The actor is recorded separately in the audit event below, so ownership
	// filters continue to show the retried task to its original user.
	preState := initialPreState(previous.Manifest)
	preState.ConnectionMode = strings.ToLower(strings.TrimSpace(previous.PreState.ConnectionMode))
	if preState.ConnectionMode == "" {
		preState.ConnectionMode = "agent"
	}
	task := Task{UserID: previous.UserID, DeploymentID: previous.DeploymentID, DeploymentName: previous.DeploymentName, ApplicationInstanceID: previous.ApplicationInstanceID, HostID: previous.HostID, Manifest: previous.Manifest, Status: Pending, Phase: "queued", Progress: 0, RollbackAvailable: true, RetryOf: previous.ID, Attempt: previous.Attempt + 1, PreState: preState, RollbackSteps: rollbackPlan(previous.Manifest, ""), AppliedSteps: []AppliedStep{}, CreatedAt: now, UpdatedAt: now}
	if strings.TrimSpace(reservedID) != "" {
		task.ID = strings.TrimSpace(reservedID)
	}
	created, err := s.Store.Create(ctx, task)
	if err == nil {
		if mirrorErr := s.mirrorTask(ctx, created); mirrorErr != nil {
			s.record(ctx, actor, "deployment.retry", previous.DeploymentID, "failed")
			return created, mirrorErr
		}
		s.record(ctx, actor, "deployment.retry", previous.DeploymentID, "success")
	}
	return created, err
}

func requireTaskConnectionMode(task Task, host hosts.Host) error {
	expected := strings.ToLower(strings.TrimSpace(task.PreState.ConnectionMode))
	if expected == "" {
		// Existing deployment tasks predate mode persistence and were executable
		// only on Agent hosts. Keep their recovery semantics fail-closed.
		expected = "agent"
	}
	if !strings.EqualFold(expected, strings.TrimSpace(host.ConnectionMode)) {
		return ErrConnectionModeChanged
	}
	return nil
}

func (s *Service) Cancel(ctx context.Context, actor hosts.User, id string) (Task, error) {
	if !isAdmin(actor) {
		return Task{}, ErrPermissionDenied
	}
	task, err := s.Get(ctx, actor, id)
	if err != nil {
		return Task{}, err
	}
	if task.Status == Pending {
		task.Status, task.Phase, task.Error, task.Progress, task.RollbackAvailable, task.UpdatedAt = Cancelled, "cancelled", "任务已取消", 100, false, s.now()
		_ = s.appendLog(ctx, task.ID, task.Phase, "info", task.Error)
		s.record(ctx, actor, "deployment.cancel", task.DeploymentID, "success")
		return s.updateTask(ctx, task)
	}
	if task.Status != Checking && task.Status != Installing && task.Status != Deploying && task.Status != HealthCheck {
		return Task{}, ErrInvalidTask
	}
	s.mu.Lock()
	if s.cancelled == nil {
		s.cancelled = map[string]bool{}
	}
	s.cancelled[task.ID] = true
	stop := s.running[task.ID]
	s.mu.Unlock()
	if stop == nil {
		return Task{}, ErrInvalidTask
	}
	stop()
	task.Status, task.Phase, task.Error, task.Progress, task.UpdatedAt = Rollback, "rollback", "任务取消，正在清理已执行步骤", 90, s.now()
	updated, updateErr := s.updateTask(ctx, task)
	s.record(ctx, actor, "deployment.cancel", task.DeploymentID, outcome(updateErr))
	return updated, updateErr
}

func (s *Service) rollbackAfterFailure(ctx context.Context, actor hosts.User, task Task, host hosts.Host, cause error) {
	task.Status, task.Phase, task.Progress, task.UpdatedAt = Rollback, "rollback", 90, s.now()
	if updated, updateErr := s.updateTask(ctx, task); updateErr == nil {
		task = updated
	} else {
		s.record(ctx, actor, "deployment.rollback", task.DeploymentID, "failed")
		_ = s.appendLog(ctx, task.ID, task.Phase, "error", "自动回滚状态保存失败")
		return
	}
	_ = s.appendLog(ctx, task.ID, task.Phase, "warn", "部署失败，开始自动回滚")
	rollbackErr := s.rollback(ctx, actor, host, &task, func(level, message string) error { return s.appendLog(ctx, task.ID, task.Phase, level, message) })
	task.Status, task.Phase, task.Progress, task.Error, task.RollbackAvailable, task.UpdatedAt = Failed, "failed", 100, sanitizeError(cause.Error()), rollbackErr != nil, s.now()
	if rollbackErr != nil {
		task.Error = fmt.Sprintf("%s；自动回滚失败", task.Error)
	}
	if _, updateErr := s.updateTask(ctx, task); updateErr != nil {
		_ = s.appendLog(ctx, task.ID, task.Phase, "error", "部署失败状态保存失败")
	}
	s.record(ctx, actor, "deployment.failed", task.DeploymentID, "failed")
	s.record(ctx, actor, "deployment.rollback", task.DeploymentID, outcome(rollbackErr))
}

func (s *Service) cancelAfterFailure(actor hosts.User, task Task, host hosts.Host) {
	rollbackContext, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	rollbackErr := s.rollback(rollbackContext, actor, host, &task, func(level, message string) error {
		return s.appendLog(rollbackContext, task.ID, "rollback", level, message)
	})
	task.Status, task.Phase, task.Progress, task.Error, task.RollbackAvailable, task.UpdatedAt = Cancelled, "cancelled", 100, "任务已取消", false, s.now()
	if rollbackErr != nil {
		task.Error = "任务已取消；清理失败"
	}
	if _, updateErr := s.updateTask(context.Background(), task); updateErr != nil {
		_ = s.appendLog(context.Background(), task.ID, task.Phase, "error", "取消状态保存失败")
	}
	s.record(context.Background(), actor, "deployment.cancel", task.DeploymentID, outcome(rollbackErr))
	s.record(context.Background(), actor, "deployment.rollback", task.DeploymentID, outcome(rollbackErr))
}

func (s *Service) rollback(ctx context.Context, actor hosts.User, host hosts.Host, task *Task, log func(string, string) error) error {
	if executor, ok := s.Executor.(StructuredRollbackExecutor); ok {
		if len(task.RollbackSteps) == 0 {
			task.RollbackSteps = rollbackPlan(task.Manifest, task.ID)
		}
		report := func(step RollbackStep) error {
			for index := range task.RollbackSteps {
				if task.RollbackSteps[index].ID == step.ID {
					task.RollbackSteps[index] = step
					break
				}
			}
			task.UpdatedAt = s.now()
			updated, err := s.updateTask(ctx, *task)
			if err == nil {
				// Keep the optimistic-concurrency token returned by the store. A
				// rollback reports several skipped/applied steps in sequence; using
				// the pre-update task for the next report makes the second write look
				// concurrent and leaves the task stuck in rollback.
				*task = updated
			}
			return err
		}
		return executor.RollbackSteps(ctx, actor, host, *task, log, report)
	}
	return s.Executor.Rollback(ctx, actor, host, task.Manifest, task.ID, log)
}

// RecoverInterrupted makes a process restart deterministic. Active tasks are
// moved to rollback, persisted, and then cleaned up through the same typed
// rollback dispatch used by normal failure handling.
func (s *Service) RecoverInterrupted(ctx context.Context, actor hosts.User) (int, error) {
	if s == nil || s.Store == nil || !isAdmin(actor) {
		return 0, ErrUnavailable
	}
	tasks, err := s.Store.List(ctx, "", "")
	if err != nil {
		return 0, err
	}
	recovered := 0
	for _, task := range tasks {
		if task.Status != Checking && task.Status != Installing && task.Status != Deploying && task.Status != HealthCheck && task.Status != Rollback {
			continue
		}
		host, hostErr := s.authorizeHost(actor, task.HostID)
		if hostErr != nil {
			task.Status, task.Phase, task.Progress, task.Error, task.RollbackAvailable, task.RecoveryState, task.UpdatedAt = Failed, "failed", 100, "任务因主机授权失败而停止，未执行恢复", true, RecoveryFailed, s.now()
			if _, updateErr := s.updateTask(context.Background(), task); updateErr != nil {
				return recovered, updateErr
			}
			s.record(context.Background(), actor, "deployment.recovered", task.DeploymentID, "failed")
			recovered++
			continue
		}
		recoveryState := RecoveryRecoverable
		if len(task.AppliedSteps) > 0 {
			recoveryState = RecoveryRollbackRequired
		}
		task.Status, task.Phase, task.Error, task.Progress, task.RecoveryState, task.UpdatedAt = Rollback, "rollback", "检测到中断任务，正在恢复已执行步骤", 90, recoveryState, s.now()
		if updated, updateErr := s.updateTask(context.Background(), task); updateErr != nil {
			return recovered, updateErr
		} else {
			task = updated
		}
		rollbackContext, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		var rollbackErr error
		if len(task.AppliedSteps) > 0 {
			rollbackErr = s.rollback(rollbackContext, actor, host, &task, func(level, message string) error {
				return s.appendLog(rollbackContext, task.ID, "rollback", level, message)
			})
		}
		cancel()
		task.Status, task.Phase, task.Progress, task.Error, task.RollbackAvailable, task.UpdatedAt = Failed, "failed", 100, "任务因进程中断已停止", rollbackErr != nil, s.now()
		if len(task.AppliedSteps) == 0 {
			task.RecoveryState = RecoveryRecoverable
		} else {
			task.RecoveryState = ""
		}
		if rollbackErr != nil {
			task.Error = "任务因进程中断停止；恢复失败"
			task.RecoveryState = RecoveryFailed
		}
		if _, updateErr := s.updateTask(context.Background(), task); updateErr != nil {
			return recovered, updateErr
		}
		s.record(context.Background(), actor, "deployment.recovered", task.DeploymentID, outcome(rollbackErr))
		recovered++
	}
	return recovered, nil
}

func (s *Service) finishCancelled(actor hosts.User, task Task, cleanup bool) {
	task.Status, task.Phase, task.Progress, task.Error, task.RollbackAvailable, task.UpdatedAt = Cancelled, "cancelled", 100, "任务已取消", cleanup, s.now()
	if _, err := s.updateTask(context.Background(), task); err != nil {
		_ = s.appendLog(context.Background(), task.ID, task.Phase, "error", "取消状态保存失败")
		s.record(context.Background(), actor, "deployment.cancel", task.DeploymentID, "failed")
		return
	}
	s.record(context.Background(), actor, "deployment.cancel", task.DeploymentID, outcome(nil))
}

func (s *Service) fail(ctx context.Context, actor hosts.User, task Task, err error) {
	task.Status, task.Phase, task.Progress, task.Error, task.RollbackAvailable, task.UpdatedAt = Failed, "failed", 100, sanitizeError(err.Error()), false, s.now()
	if _, updateErr := s.updateTask(ctx, task); updateErr != nil {
		_ = s.appendLog(ctx, task.ID, task.Phase, "error", "失败状态保存失败")
	}
	_ = s.appendLog(ctx, task.ID, task.Phase, "error", task.Error)
	s.record(ctx, actor, "deployment.failed", task.DeploymentID, "failed")
}

func (s *Service) appendLog(ctx context.Context, taskID, phase, level, message string) error {
	if s == nil || s.Store == nil {
		return ErrUnavailable
	}
	message = sanitizeError(message)
	return s.Store.AppendLog(ctx, taskID, Log{Phase: phase, Level: level, Message: message, CreatedAt: s.now()})
}

func (s *Service) clearExecution(id string) {
	s.mu.Lock()
	if s.running != nil {
		delete(s.running, id)
	}
	if s.cancelled != nil {
		delete(s.cancelled, id)
	}
	s.mu.Unlock()
}

func (s *Service) isCancelled(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cancelled != nil && s.cancelled[id]
}

func (s *Service) manifest(id string) (Manifest, error) {
	manifest, ok := Find(strings.TrimSpace(id))
	if !ok {
		return Manifest{}, ErrInvalidManifest
	}
	return manifest, nil
}

func (s *Service) requirePlugin(ctx context.Context) error {
	if s == nil || s.Plugins == nil {
		return ErrUnavailable
	}
	item, err := s.Plugins.Get(ctx, PluginID)
	if err != nil {
		return ErrPluginDisabled
	}
	if !item.Enabled {
		return ErrPluginDisabled
	}
	return nil
}

func (s *Service) authorizeHost(actor hosts.User, id string) (hosts.Host, error) {
	if s == nil || s.Hosts == nil {
		return hosts.Host{}, ErrUnavailable
	}
	host, err := s.Hosts.AuthorizeHost(actor, strings.TrimSpace(id))
	if err != nil {
		return hosts.Host{}, ErrPermissionDenied
	}
	return host, nil
}

func (s *Service) filterHostAccess(items []Task, actor hosts.User) []Task {
	if isAdmin(actor) {
		return items
	}
	result := make([]Task, 0, len(items))
	for _, item := range items {
		if _, err := s.authorizeHost(actor, item.HostID); err == nil {
			result = append(result, item)
		}
	}
	return result
}

func (s *Service) now() time.Time {
	if s != nil && s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) record(ctx context.Context, actor hosts.User, action, target, result string) {
	audit.RecordBestEffort(ctx, s.Audit, audit.Event{UserID: actor.ID, Username: actor.ID, Role: actor.Role, Action: action, Target: target, Outcome: result, Message: "deployment lifecycle operation"})
}

func isAdmin(actor hosts.User) bool { return strings.EqualFold(strings.TrimSpace(actor.Role), "admin") }
func outcome(err error) string {
	if err == nil {
		return "success"
	}
	return "failed"
}
func sanitizeError(value string) string {
	lower := strings.ToLower(value)
	for _, marker := range []string{"password", "token", "secret", "credential", "api_key", "authorization"} {
		if strings.Contains(lower, marker) {
			return "部署执行结果包含敏感字段，已过滤"
		}
	}
	return value
}
