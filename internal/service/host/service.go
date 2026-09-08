// Package host contains V8 Host business workflows.
package host

import (
	"context"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	hostrepository "github.com/dapenginfo/server-panel-v4/internal/repository/host"
)

type HostService struct {
	repository hostrepository.Repository
}

func NewHostService(repository hostrepository.Repository) *HostService {
	return &HostService{repository: repository}
}

func (s *HostService) List(ctx context.Context, actor hosts.User) ([]hosts.Host, error) {
	return s.repository.List(ctx, actor)
}

func (s *HostService) Get(ctx context.Context, actor hosts.User, id string) (hosts.Host, error) {
	return s.repository.Get(ctx, actor, id)
}
