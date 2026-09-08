// Package deployment is the V8 service-layer facade for the Agent-only
// deployment runtime. HTTP handlers depend on this facade rather than on
// manifest parsing, task transitions, or transport details.
package deployment

import (
	"context"

	core "github.com/dapenginfo/server-panel-v4/internal/deployment"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type Service struct{ runtime *core.Service }

func NewService(runtime *core.Service) *Service { return &Service{runtime: runtime} }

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
	return s.runtime.Cancel(ctx, actor, id)
}

func (s *Service) Retry(ctx context.Context, actor hosts.User, id string) (core.Task, error) {
	return s.runtime.Retry(ctx, actor, id)
}
