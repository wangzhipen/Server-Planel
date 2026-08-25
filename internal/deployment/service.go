package deployment

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	pluginregistry "github.com/dapenginfo/server-panel-v4/internal/plugin"
)

var (
	ErrPermissionDenied = errors.New("deployment permission denied")
	ErrUnavailable      = errors.New("deployment runtime is unavailable")
	ErrConfirmation     = errors.New("deployment confirmation is required")
	ErrPluginDisabled   = errors.New("deployment plugin is disabled")
)

type HostReader interface {
	AuthorizeHost(hosts.User, string) (hosts.Host, error)
}

type PluginReader interface {
	Get(context.Context, string) (pluginregistry.Plugin, error)
}

type Service struct {
	Hosts    HostReader
	Plugins  PluginReader
	Store    Store
	Detector EnvironmentDetector
	Executor Executor
	Audit    audit.Recorder
	Now      func() time.Time
}

func NewService(hostsReader HostReader, plugins PluginReader, store Store, detector EnvironmentDetector, executor Executor, recorder audit.Recorder) *Service {
	return &Service{Hosts: hostsReader, Plugins: plugins, Store: store, Detector: detector, Executor: executor, Audit: recorder, Now: time.Now}
}

func (s *Service) Catalog() []Manifest { return Catalog() }

func (s *Service) Plan(ctx context.Context, actor hosts.User, deploymentID, hostID string) (Manifest, Environment, []string, []string, error) {
	manifest, err := s.manifest(deploymentID)
	if err != nil {
		return Manifest{}, Environment{}, nil, nil, err
	}
	host, err := s.authorizeHost(actor, hostID)
	if err != nil {
		return Manifest{}, Environment{}, nil, nil, err
	}
	if err := s.requirePlugin(ctx); err != nil {
		return Manifest{}, Environment{}, nil, nil, err
	}
	if s.Detector == nil {
		return Manifest{}, Environment{}, nil, nil, ErrUnavailable
	}
	env, err := s.Detector.Detect(ctx, actor, host)
	if err != nil {
		return Manifest{}, Environment{}, nil, nil, err
	}
	steps := []string{"检查主机系统与 Agent 能力"}
	warnings := []string{}
	if manifest.Install.Mode == "native-package" {
		steps = append(steps, "通过 Agent 安装受控软件包", "执行服务健康检查")
	} else {
		steps = append(steps, "通过 Agent 启动 Docker Compose", "执行 Docker 健康检查")
	}
	if !compatible(manifest, env) {
		warnings = append(warnings, "当前主机环境不满足该部署的声明式要求")
	}
	if env.PackageManager == "unknown" {
		warnings = append(warnings, "未识别包管理器，执行前需要确认 Agent 能力")
	}
	s.record(ctx, actor, "deployment.plan", manifest.ID, "success")
	return manifest, env, steps, warnings, nil
}

func (s *Service) Create(ctx context.Context, actor hosts.User, deploymentID, hostID string, confirm bool) (Task, error) {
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
	if _, err = s.authorizeHost(actor, hostID); err != nil {
		return Task{}, err
	}
	if s.Store == nil {
		return Task{}, ErrUnavailable
	}
	now := s.now()
	task := Task{UserID: actor.ID, DeploymentID: manifest.ID, DeploymentName: manifest.Name, HostID: hostID, Manifest: manifest, Status: Pending, Phase: "queued", Progress: 0, RollbackAvailable: true, CreatedAt: now, UpdatedAt: now}
	created, err := s.Store.Create(ctx, task)
	if err == nil {
		s.record(ctx, actor, "deployment.create", manifest.ID, "success")
	}
	return created, err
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
	task.Status, task.Phase, task.Progress, task.UpdatedAt = Checking, "checking", 5, s.now()
	if _, err = s.Store.Update(ctx, task); err != nil {
		return Task{}, err
	}
	s.record(ctx, actor, "deployment.start", task.DeploymentID, "success")
	go s.execute(context.Background(), actor, task)
	return task, nil
}

func (s *Service) execute(ctx context.Context, actor hosts.User, task Task) {
	log := func(level, message string) error { return s.appendLog(ctx, task.ID, task.Phase, level, message) }
	if s.Detector == nil || s.Executor == nil {
		s.fail(ctx, actor, task, errors.New("Agent deployment executor is unavailable"))
		return
	}
	host, err := s.authorizeHost(actor, task.HostID)
	if err != nil {
		s.fail(ctx, actor, task, err)
		return
	}
	env, err := s.Detector.Detect(ctx, actor, host)
	if err != nil || !compatible(task.Manifest, env) {
		if err == nil {
			err = errors.New("target environment does not satisfy deployment requirements")
		}
		s.fail(ctx, actor, task, err)
		return
	}
	_ = log("info", "环境检查通过："+env.OS+" / "+env.PackageManager)
	task.Status, task.Phase, task.Progress, task.UpdatedAt = Installing, "installing", 25, s.now()
	_, _ = s.Store.Update(ctx, task)
	if err = s.Executor.Install(ctx, actor, host, task.Manifest, log); err != nil {
		s.rollbackAfterFailure(ctx, actor, task, host, err)
		return
	}
	task.Status, task.Phase, task.Progress, task.UpdatedAt = Deploying, "deploying", 70, s.now()
	_, _ = s.Store.Update(ctx, task)
	task.Status, task.Phase, task.Progress, task.UpdatedAt = HealthCheck, "health_check", 85, s.now()
	_, _ = s.Store.Update(ctx, task)
	if err = s.Executor.Health(ctx, actor, host, task.Manifest, log); err != nil {
		s.rollbackAfterFailure(ctx, actor, task, host, err)
		return
	}
	task.Status, task.Phase, task.Progress, task.RollbackAvailable, task.UpdatedAt = Completed, "completed", 100, false, s.now()
	_, _ = s.Store.Update(ctx, task)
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
	task.Status, task.Phase, task.Progress, task.UpdatedAt = Rollback, "rollback", 90, s.now()
	_, _ = s.Store.Update(ctx, task)
	rollbackErr := s.Executor.Rollback(ctx, actor, host, task.Manifest, func(level, message string) error { return s.appendLog(ctx, task.ID, task.Phase, level, message) })
	if rollbackErr != nil {
		task.Error, task.RollbackAvailable = sanitizeError(rollbackErr.Error()), true
	} else {
		task.Error, task.RollbackAvailable = "", false
	}
	task.Status, task.Progress, task.UpdatedAt = Failed, 100, s.now()
	updated, _ := s.Store.Update(ctx, task)
	s.record(ctx, actor, "deployment.rollback", task.DeploymentID, outcome(rollbackErr))
	return updated, rollbackErr
}

func (s *Service) Cancel(ctx context.Context, actor hosts.User, id string) (Task, error) {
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
	task.Status, task.Phase, task.Error, task.Progress, task.UpdatedAt = Failed, "cancelled", "任务已取消", 100, s.now()
	_ = s.appendLog(ctx, task.ID, task.Phase, "info", task.Error)
	return s.Store.Update(ctx, task)
}

func (s *Service) rollbackAfterFailure(ctx context.Context, actor hosts.User, task Task, host hosts.Host, cause error) {
	task.Status, task.Phase, task.Progress, task.UpdatedAt = Rollback, "rollback", 90, s.now()
	_, _ = s.Store.Update(ctx, task)
	_ = s.appendLog(ctx, task.ID, task.Phase, "warn", "部署失败，开始自动回滚")
	rollbackErr := s.Executor.Rollback(ctx, actor, host, task.Manifest, func(level, message string) error { return s.appendLog(ctx, task.ID, task.Phase, level, message) })
	task.Status, task.Phase, task.Progress, task.Error, task.RollbackAvailable, task.UpdatedAt = Failed, "failed", 100, sanitizeError(cause.Error()), rollbackErr != nil, s.now()
	if rollbackErr != nil {
		task.Error = fmt.Sprintf("%s；自动回滚失败", task.Error)
	}
	_, _ = s.Store.Update(ctx, task)
	s.record(ctx, actor, "deployment.failed", task.DeploymentID, "failed")
}

func (s *Service) fail(ctx context.Context, actor hosts.User, task Task, err error) {
	task.Status, task.Phase, task.Progress, task.Error, task.RollbackAvailable, task.UpdatedAt = Failed, "failed", 100, sanitizeError(err.Error()), false, s.now()
	_, _ = s.Store.Update(ctx, task)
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
