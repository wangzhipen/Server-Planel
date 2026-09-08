// Package host contains V8 Host business workflows.
package host

import (
	"context"

	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	hostrepository "github.com/dapenginfo/server-panel-v4/internal/repository/host"
)

type HostService struct {
	repository         hostrepository.Repository
	writer             HostWriter
	audit              func(context.Context, hosts.User, string, string, string, string)
	credentialResolver interface {
		Resolve(string) (credentials.Secret, error)
	}
}

// SetAudit wires the host service to the platform audit sink without making
// persistence or HTTP concerns part of the service. Destructive host changes
// therefore remain traceable even when they enter through the generated V8
// handler rather than the legacy page handler.
func (s *HostService) SetAudit(audit func(context.Context, hosts.User, string, string, string, string)) {
	if s != nil {
		s.audit = audit
	}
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

func (s *HostService) SetCredentialResolver(resolver interface {
	Resolve(string) (credentials.Secret, error)
}) {
	if s != nil {
		s.credentialResolver = resolver
	}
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
	if err := s.validateCredential(host); err != nil {
		return hosts.Host{}, err
	}
	return s.writer.Create(ctx, host)
}

func (s *HostService) Update(ctx context.Context, actor hosts.User, id string, host hosts.Host) (hosts.Host, error) {
	if actor.Role != "admin" || s == nil || s.writer == nil {
		return hosts.Host{}, hosts.ErrDenied
	}
	if err := s.validateCredential(host); err != nil {
		return hosts.Host{}, err
	}
	return s.writer.Update(ctx, id, host)
}

func (s *HostService) validateCredential(host hosts.Host) error {
	if host.ConnectionMode != "direct" || host.CredentialID == "" || s.credentialResolver == nil {
		return nil
	}
	if _, err := s.credentialResolver.Resolve(host.CredentialID); err != nil {
		return hosts.ErrInvalidHost
	}
	return nil
}

func (s *HostService) Delete(ctx context.Context, actor hosts.User, id string) error {
	if actor.Role != "admin" || s == nil || s.writer == nil {
		if s != nil && s.audit != nil {
			s.audit(ctx, actor, "host.delete", id, "failed", "host deletion denied")
		}
		return hosts.ErrDenied
	}
	err := s.writer.Delete(ctx, id)
	if s.audit != nil {
		outcome, message := "success", "host deleted"
		if err != nil {
			outcome, message = "failed", "host deletion failed"
		}
		s.audit(ctx, actor, "host.delete", id, outcome, message)
	}
	return err
}
