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
	desktopProtocols := map[DesktopProtocol]ProtocolCapability{}
	if value.RDP != nil {
		desktopProtocols[ProtocolRDP] = ProtocolCapability{Supported: value.RDP.Supported, Enabled: value.RDP.Enabled, ServiceRunning: value.RDP.ServiceRunning, Listener: value.RDP.Listener, Installed: value.RDP.Installed, Running: value.RDP.Running, Port: value.RDP.Port, Provider: value.RDP.Provider, Reason: value.RDP.Reason}
	}
	if value.VNC != nil {
		desktopProtocols[ProtocolVNC] = ProtocolCapability{Supported: value.VNC.Supported, Enabled: value.VNC.Enabled, ServiceRunning: value.VNC.ServiceRunning, Listener: value.VNC.Listener, Installed: value.VNC.Installed, Running: value.VNC.Running, Port: value.VNC.Port, Provider: value.VNC.Provider, Reason: value.VNC.Reason}
	}
	if len(desktopProtocols) == 0 {
		for _, item := range protocols {
			port := 5900
			provider := "vnc"
			if item == ProtocolRDP {
				port, provider = 3389, "windows-rdp"
			}
			desktopProtocols[item] = ProtocolCapability{Supported: true, Enabled: true, ServiceRunning: true, Listener: true, Running: true, Port: port, Provider: provider}
		}
	}
	return Capability{Supported: value.Supported, PreferredProtocol: preferred, AvailableProtocols: protocols, Reason: value.Reason, Protocols: desktopProtocols}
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

type ProvisionResult struct {
	State   string
	Message string
}

// Provision is fail-closed. Installing a desktop server requires a privileged,
// platform-specific package workflow and is never silently performed by an
// API call. Existing providers are reported as ready; otherwise callers get a
// precise actionable state for the UI.
func (s *RemoteDesktopService) Provision(ctx context.Context, user hosts.User, hostID string, provider DesktopProtocol, confirm bool) (ProvisionResult, error) {
	if !confirm {
		return ProvisionResult{State: "confirmation_required", Message: "desktop provisioning requires confirm=true"}, ErrProvisionUnavailable
	}
	if provider != ProtocolAuto && provider != ProtocolRDP && provider != ProtocolVNC {
		return ProvisionResult{State: "unsupported_provider"}, ErrInvalidProtocol
	}
	capability, err := s.Capability(ctx, user, hostID)
	if err != nil {
		return ProvisionResult{}, err
	}
	if provider == ProtocolAuto {
		provider = capability.PreferredProtocol
	}
	if item, ok := capability.Protocols[provider]; ok && item.Supported && item.Listener {
		return ProvisionResult{State: "already_ready", Message: "desktop provider is already available"}, nil
	}
	if provider == ProtocolRDP {
		return ProvisionResult{State: "rdp_service_required", Message: "enable an OS-supported RDP service before connecting"}, ErrProvisionUnavailable
	}
	return ProvisionResult{State: "vnc_server_required", Message: "install and configure a localhost VNC server, then refresh capabilities"}, ErrProvisionUnavailable
}
