package remote

import (
	"context"
	"errors"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// RemoteDesktopService is the server-side capability and session boundary.
// It never accepts a browser-supplied address or port.
type RemoteDesktopService struct {
	hosts interface {
		AuthorizeHost(hosts.User, string) (hosts.Host, error)
	}
	agents interface {
		ByHost(context.Context, string) (agent.Record, error)
	}
	desktop *Desktop
}

func NewRemoteDesktopService(authorizer interface {
	AuthorizeHost(hosts.User, string) (hosts.Host, error)
}, agents interface {
	ByHost(context.Context, string) (agent.Record, error)
}) *RemoteDesktopService {
	return &RemoteDesktopService{hosts: authorizer, agents: agents, desktop: NewDesktop(authorizer)}
}

func (s *RemoteDesktopService) Capability(ctx context.Context, user hosts.User, hostID string) (Capability, error) {
	if s == nil || s.hosts == nil || s.agents == nil {
		return Capability{}, errors.New("remote desktop service unavailable")
	}
	if _, err := s.hosts.AuthorizeHost(user, hostID); err != nil {
		return Capability{}, err
	}
	record, err := s.agents.ByHost(ctx, hostID)
	if err != nil {
		return Capability{}, err
	}
	return capabilityFromProtocol(record.Identity.RemoteDesktop), nil
}

func capabilityFromProtocol(value protocol.RemoteDesktop) Capability {
	protocols := make([]DesktopProtocol, 0, len(value.AvailableProtocols))
	for _, item := range value.AvailableProtocols {
		switch DesktopProtocol(item) {
		case ProtocolRDP, ProtocolVNC:
			protocols = append(protocols, DesktopProtocol(item))
		}
	}
	preferred := DesktopProtocol(value.PreferredProtocol)
	if preferred != ProtocolRDP && preferred != ProtocolVNC && len(protocols) > 0 {
		preferred = protocols[0]
	}
	return Capability{Supported: value.Supported, PreferredProtocol: preferred, AvailableProtocols: protocols, Reason: value.Reason}
}

func (s *RemoteDesktopService) ConnectAs(ctx context.Context, user hosts.User, hostID string, requested DesktopProtocol, credential Credential) (Session, error) {
	capability, err := s.Capability(ctx, user, hostID)
	if err != nil {
		return Session{}, err
	}
	return s.desktop.Open(ctx, user, hostID, requested, capability, credential)
}

// Connect is the minimal user-id entry point. Callers that have a role should
// use ConnectAs so admin access remains explicit.
func (s *RemoteDesktopService) Connect(userID, hostID string, requested DesktopProtocol) (Session, error) {
	return s.ConnectAs(context.Background(), hosts.User{ID: userID}, hostID, requested, Credential{})
}

func (s *RemoteDesktopService) Close(id string) {
	if s != nil && s.desktop != nil {
		s.desktop.Close(id)
	}
}
func (s *RemoteDesktopService) Get(userID, id string) (Session, error) {
	if s == nil || s.desktop == nil {
		return Session{}, errors.New("remote desktop service unavailable")
	}
	return s.desktop.Get(userID, id)
}
