// Package deployment is the V8 service-layer facade for the Agent-only
// deployment runtime. HTTP handlers depend on this facade rather than on
// manifest parsing, task transitions, or transport details.
package deployment

import (
	"context"
	"errors"

	core "github.com/dapenginfo/server-panel-v4/internal/deployment"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

type Service struct {
	runtime *core.Service
	tasks   *taskcenter.Service
}

func NewService(runtime *core.Service, tasks ...*taskcenter.Service) *Service {
	service := &Service{runtime: runtime}
	if len(tasks) > 0 && runtime != nil {
		service.tasks = tasks[0]
		runtime.SetTaskCenter(service.tasks)
	}
	return service
}

func (s *Service) SetTaskCenter(tasks *taskcenter.Service) {
	if s == nil {
		return
	}
	s.tasks = tasks
	if s.runtime != nil {
		s.runtime.SetTaskCenter(tasks)
	}
}

func (s *Service) Catalog() []core.Manifest { return s.runtime.Catalog() }

func (s *Service) Plan(ctx context.Context, actor hosts.User, id, hostID string) (core.Manifest, core.Environment, core.PrerequisiteResult, []string, []string, error) {
	return s.runtime.Plan(ctx, actor, id, hostID)
}

func (s *Service) Create(ctx context.Context, actor hosts.User, id, hostID string, confirm bool) (core.Task, error) {
	return s.runtime.Create(ctx, actor, id, hostID, confirm)
}

func (s *Service) CreateApplication(ctx context.Context, actor hosts.User, id, hostID, applicationInstanceID string, confirm bool) (core.Task, error) {
	return s.runtime.CreateApplication(ctx, actor, id, hostID, applicationInstanceID, confirm)
}

func (s *Service) CreateApplicationReserved(ctx context.Context, actor hosts.User, id, hostID, instanceID, taskID string, confirm bool) (core.Task, error) {
	return s.runtime.CreateApplicationReserved(ctx, actor, id, hostID, instanceID, taskID, confirm)
}

func (s *Service) List(ctx context.Context, actor hosts.User) ([]core.Task, error) {
	return s.runtime.List(ctx, actor)
}

func (s *Service) Get(ctx context.Context, actor hosts.User, id string) (core.Task, error) {
	return s.runtime.Get(ctx, actor, id)
}

func (s *Service) Logs(ctx context.Context, actor hosts.User, id string) ([]core.Log, error) {
	return s.runtime.Logs(ctx, actor, id)
}

func (s *Service) Start(ctx context.Context, actor hosts.User, id string) (core.Task, error) {
	return s.runtime.Start(ctx, actor, id)
}

func (s *Service) Rollback(ctx context.Context, actor hosts.User, id string, confirm bool) (core.Task, error) {
	return s.runtime.Rollback(ctx, actor, id, confirm)
}

func (s *Service) Cancel(ctx context.Context, actor hosts.User, id string) (core.Task, error) {
	if s.tasks != nil && actor.Role == "admin" {
		item, err := s.tasks.Cancel(ctx, actor.ID, actor.Role, id)
		if err != nil {
			if errors.Is(err, taskcenter.ErrNotFound) {
				return s.runtime.Cancel(ctx, actor, id)
			}
			return core.Task{}, err
		}
		// The deployment adapter performs the source cancellation. Read the
		// runtime row again so the HTTP response reflects the executor's
		// acknowledged state instead of the Task Center mirror alone.
		return s.runtime.Get(ctx, actor, item.ID)
	}
	return s.runtime.Cancel(ctx, actor, id)
}

func (s *Service) Retry(ctx context.Context, actor hosts.User, id string) (core.Task, error) {
	if s.tasks != nil {
		item, err := s.tasks.Retry(ctx, actor.ID, actor.Role, id)
		if err != nil {
			return core.Task{}, err
		}
		return s.runtime.Get(ctx, actor, item.ID)
	}
	return s.runtime.Retry(ctx, actor, id)
}

// TaskCenterAdapter executes a reserved deployment retry under the shared
// lifecycle. The durable reservation is created before this adapter is
// called, so duplicate HTTP requests cannot repeat deployment side effects.
type TaskCenterAdapter struct{ Runtime *Service }

func (a TaskCenterAdapter) Cancel(ctx context.Context, item taskcenter.Task) (taskcenter.Task, error) {
	if a.Runtime == nil {
		return taskcenter.Task{}, taskcenter.ErrInvalidTask
	}
	updated, err := a.Runtime.runtime.Cancel(ctx, hosts.User{ID: item.UserID, Role: "admin"}, item.ID)
	if err != nil {
		return taskcenter.Task{}, err
	}
	return toTaskCenter(updated), nil
}

func (a TaskCenterAdapter) Retry(ctx context.Context, actor hosts.User, previous, reserved taskcenter.Task) (taskcenter.Task, error) {
	if a.Runtime == nil {
		return taskcenter.Task{}, taskcenter.ErrInvalidTask
	}
	updated, err := a.Runtime.runtime.RetryWithID(ctx, actor, previous.ID, reserved.ID)
	if err != nil {
		return taskcenter.Task{}, err
	}
	return toTaskCenter(updated), nil
}

func (a TaskCenterAdapter) RecoverInterrupted(ctx context.Context, actor hosts.User, item taskcenter.Task) (taskcenter.Task, error) {
	if a.Runtime != nil && a.Runtime.runtime != nil {
		if current, err := a.Runtime.runtime.Get(ctx, actor, item.ID); err == nil {
			return toTaskCenter(current), nil
		}
	}
	return item, nil
}

func toTaskCenter(item core.Task) taskcenter.Task {
	status := taskcenter.Queued
	switch item.Status {
	case core.Checking, core.Installing, core.Deploying, core.HealthCheck, core.Rollback:
		status = taskcenter.Running
	case core.Completed:
		status = taskcenter.Success
	case core.Failed:
		status = taskcenter.Failed
	case core.Cancelled:
		status = taskcenter.Cancelled
	}
	return taskcenter.Task{ID: item.ID, UserID: item.UserID, Source: taskcenter.SourceDeployment, SourceID: item.ID, HostID: item.HostID, Name: item.DeploymentName, Status: status, Progress: item.Progress, Attempt: item.Attempt, RetryOf: item.RetryOf, Message: item.Error}
}
