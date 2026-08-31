// Package host contains V8 Host business workflows.
package host

import (
	"context"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	hostrepository "github.com/dapenginfo/server-panel-v4/internal/repository/host"
)

type HostService struct {
	repository hostrepository.Repository
	writer     HostWriter
}

type HostWriter interface {
	Create(context.Context, hosts.Host) (hosts.Host, error)
	Update(context.Context, string, hosts.Host) (hosts.Host, error)
	Delete(context.Context, string) error
}

func NewHostService(repository hostrepository.Repository, writers ...HostWriter) *HostService {
	service := &HostService{repository: repository}
	if len(writers) > 0 {
		service.writer = writers[0]
	}
	return service
}

func (s *HostService) List(ctx context.Context, actor hosts.User) ([]hosts.Host, error) {
	return s.repository.List(ctx, actor)
}

func (s *HostService) Get(ctx context.Context, actor hosts.User, id string) (hosts.Host, error) {
	return s.repository.Get(ctx, actor, id)
}

func (s *HostService) Create(ctx context.Context, actor hosts.User, host hosts.Host) (hosts.Host, error) {
	if actor.Role != "admin" || s == nil || s.writer == nil {
		return hosts.Host{}, hosts.ErrDenied
	}
	return s.writer.Create(ctx, host)
}

func (s *HostService) Update(ctx context.Context, actor hosts.User, id string, host hosts.Host) (hosts.Host, error) {
	if actor.Role != "admin" || s == nil || s.writer == nil {
		return hosts.Host{}, hosts.ErrDenied
	}
	return s.writer.Update(ctx, id, host)
}

func (s *HostService) Delete(ctx context.Context, actor hosts.User, id string) error {
	if actor.Role != "admin" || s == nil || s.writer == nil {
		return hosts.ErrDenied
	}
	return s.writer.Delete(ctx, id)
}
