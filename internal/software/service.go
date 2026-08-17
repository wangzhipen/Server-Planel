package software

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

var (
	ErrInvalidTask = errors.New("software task is invalid")
	ErrUnavailable = errors.New("software deployment is unavailable")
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

type Service struct {
	Hosts    HostReader
	Store    Store
	Executor Executor
	Now      func() time.Time
	Timeout  time.Duration

	mu      sync.Mutex
	running map[string]context.CancelFunc
}

func NewService(hosts HostReader, store Store, executor Executor) *Service {
	return &Service{Hosts: hosts, Store: store, Executor: executor, Now: time.Now, Timeout: 30 * time.Minute, running: map[string]context.CancelFunc{}}
}

func (s *Service) Catalog() []Software { return ListCatalog() }
func (s *Service) Bundles() []Bundle   { return ListBundles() }

func (s *Service) Plan(bundleID, version string, componentVersions map[string]string, targetDir string) (Plan, error) {
	return BuildBundlePlan(bundleID, version, componentVersions, targetDir)
}

func (s *Service) Create(ctx context.Context, user hosts.User, hostID, operation, softwareID, version, targetDir string) (Task, error) {
	if s == nil || s.Hosts == nil || s.Store == nil {
		return Task{}, ErrUnavailable
	}
	if operation != "install" && operation != "uninstall" {
		return Task{}, ErrInvalidTask
	}
	item, ok := GetSoftware(softwareID)
	if !ok {
		return Task{}, ErrUnsupportedSoftware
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
	task := Task{UserID: user.ID, HostID: host.ID, HostName: host.Name, HostAddress: host.Address, Operation: operation, Software: item.ID, Version: version, TargetDir: targetDir, Status: Pending, Phase: "queued"}
	return s.Store.Create(ctx, task)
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

func (s *Service) Cancel(ctx context.Context, user hosts.User, id string) (Task, bool, error) {
	task, err := s.Get(ctx, user, id)
	if err != nil {
		return Task{}, false, err
	}
	task, running, err := s.Store.Cancel(ctx, task.ID, s.now())
	if err == nil && running {
		s.mu.Lock()
		if stop := s.running[id]; stop != nil {
			stop()
		}
		s.mu.Unlock()
	}
	return task, running, err
}

func (s *Service) Start(ctx context.Context, user hosts.User, id string) error {
	if s == nil || s.Hosts == nil || s.Store == nil || s.Executor == nil {
		return ErrUnavailable
	}
	task, err := s.Get(ctx, user, id)
	if err != nil {
		return err
	}
	if task.Status != Pending {
		return ErrInvalidTransition
	}
	task, err = s.Store.MarkRunning(ctx, id, s.now())
	if err != nil {
		return err
	}
	go s.execute(context.Background(), user, task)
	return nil
}

func (s *Service) execute(parent context.Context, user hosts.User, task Task) {
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Minute
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	s.mu.Lock()
	s.running[task.ID] = cancel
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		delete(s.running, task.ID)
		s.mu.Unlock()
	}()
	var host hosts.Host
	err := ErrUnavailable
	if s.Hosts != nil {
		host, err = s.Hosts.AuthorizeHost(user, task.HostID)
	}
	if err == nil {
		_, err = s.Store.UpdateProgress(context.Background(), task.ID, "preflight", 10, s.now())
		if err == nil {
			var logErr error
			err = s.Executor.Execute(ctx, user, host, task, func(stream, message string) error {
				if logErr != nil {
					return logErr
				}
				logErr = s.Store.AppendLog(context.Background(), task.ID, stream, redact(message), s.now())
				return logErr
			})
			if err == nil && logErr != nil {
				err = logErr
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
		if _, finishErr := s.Store.Finish(context.Background(), task.ID, status, phase, code, message, "软件部署未完成", nil, s.now()); finishErr != nil {
			// The task remains running when the terminal state cannot be persisted;
			// startup recovery will mark it interrupted instead of claiming success.
			return
		}
		return
	}
	if _, finishErr := s.Store.Finish(context.Background(), task.ID, Success, "completed", "", "", "软件部署与验证完成", nil, s.now()); finishErr != nil {
		return
	}
}

func (s *Service) RecoverInterrupted(ctx context.Context) (int, error) {
	if s == nil || s.Store == nil {
		return 0, ErrUnavailable
	}
	return s.Store.RecoverInterrupted(ctx, s.now())
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func redact(value string) string {
	value = strings.ReplaceAll(value, "\r", "")
	for _, key := range []string{"password", "token", "credential", "private key", "secret", "authorization"} {
		if strings.Contains(strings.ToLower(value), key) {
			return "[REDACTED]"
		}
	}
	if len(value) > 16<<10 {
		return value[:16<<10]
	}
	return value
}
