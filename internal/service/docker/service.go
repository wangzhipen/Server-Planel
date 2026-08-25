// Package docker contains the V8 Docker business seam. It keeps Host access
// and the existing agent/SSH controller behind a small interface so the V4
// handler can remain unchanged during migration.
package docker

import (
	"context"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	core "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type Controller interface {
	ValidateRequest(protocol.DockerRequest) error
	Execute(context.Context, hosts.User, string, protocol.DockerRequest) (protocol.DockerResponse, error)
	Refresh(context.Context, hosts.User, string) (core.Snapshot, error)
}

type HostAccess interface {
	AuthorizeHost(hosts.User, string) (hosts.Host, error)
}

type Service struct {
	controller Controller
	access     HostAccess
}

func NewService(controller Controller, access HostAccess) *Service {
	return &Service{controller: controller, access: access}
}

func (s *Service) authorize(actor hosts.User, hostID string) error {
	if s == nil || s.controller == nil || s.access == nil {
		return core.ErrUnavailable
	}
	if strings.TrimSpace(hostID) == "" {
		return core.ErrInvalid
	}
	if _, err := s.access.AuthorizeHost(actor, hostID); err != nil {
		return err
	}
	return nil
}

func (s *Service) Snapshot(ctx context.Context, actor hosts.User, hostID string) (core.Snapshot, error) {
	if err := s.authorize(actor, hostID); err != nil {
		return core.Snapshot{}, err
	}
	return s.controller.Refresh(ctx, actor, hostID)
}

func (s *Service) Logs(ctx context.Context, actor hosts.User, hostID string, containerID string, tail int) ([]string, error) {
	if tail <= 0 {
		tail = 200
	}
	response, err := s.Action(ctx, actor, hostID, protocol.DockerRequest{Action: "logs", ContainerID: strings.TrimSpace(containerID), Tail: tail})
	if err != nil {
		return nil, err
	}
	return response.Logs, nil
}

func (s *Service) Action(ctx context.Context, actor hosts.User, hostID string, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	if err := s.authorize(actor, hostID); err != nil {
		return protocol.DockerResponse{}, err
	}
	if err := s.controller.ValidateRequest(request); err != nil {
		return protocol.DockerResponse{}, core.ErrInvalid
	}
	return s.controller.Execute(ctx, actor, hostID, request)
}
