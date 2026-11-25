package remote

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/netip"
	"strings"
	"time"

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
	desktop   *Desktop
	transport interface{ Online(string) bool }
	direct    DirectDesktop
}

// DirectDesktop serves VNC on Direct SSH hosts: capability probing over SSH,
// and an optional one-shot provisioning of a localhost-only VNC server.
type DirectDesktop interface {
	Probe(context.Context, hosts.User, string) (Capability, error)
	Provision(context.Context, hosts.User, string, DirectProvisionRequest) error
	ProvisionStatus(string) (state, message string)
}

type DirectProvisionRequest struct {
	Password string
	// Desktop is "light" (terminal session, base repositories only) or
	// "xfce" (full Xfce desktop; may need EPEL on RHEL-family hosts).
	Desktop string
}

var ErrProvisionPassword = errors.New("a VNC password of 6-8 characters is required")

// SetDirectDesktop enables remote desktop on Direct SSH hosts.
func (s *RemoteDesktopService) SetDirectDesktop(direct DirectDesktop) {
	if s != nil {
		s.direct = direct
	}
}

func (s *RemoteDesktopService) directStatus(ctx context.Context, user hosts.User, host hosts.Host) RemoteDesktopStatus {
	status := RemoteDesktopStatus{HostID: host.ID, Transport: "direct", RelayOnline: true, RecommendedProtocol: ProtocolVNC, Target: DesktopTarget{Mode: TargetLocal, Host: "127.0.0.1", Port: 5901}, State: "offline", UpdatedAt: time.Now().UTC()}
	status.Revision = status.UpdatedAt.UnixNano()
	if state, message := s.direct.ProvisionStatus(host.ID); state == "running" {
		status.State, status.ReasonCode, status.Reason = "provisioning", "VNC_PROVISIONING", message
		return status
	} else if state == "failed" {
		status.Reason = message
	}
	probeCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	capability, err := s.direct.Probe(probeCtx, user, host.ID)
	if err != nil {
		status.RelayOnline = false
		status.ReasonCode, status.Reason = ReasonTargetUnreachable, "无法通过 SSH 连接主机"
		return status
	}
	status.VNC = capability.Protocols[ProtocolVNC]
	if status.VNC.Port > 0 {
		status.Target.Port = status.VNC.Port
	}
	switch {
	case status.VNC.Listener:
		status.DesktopReady, status.State, status.ReasonCode = true, "ready", ReasonDesktopReady
		status.Reason = "VNC 服务已就绪（经 SSH 隧道连接）"
	case status.VNC.Installed:
		status.ReasonCode = ReasonVNCServiceStopped
		if status.Reason == "" {
			status.Reason = "已安装 VNC，但没有在 5900/5901 端口监听"
		}
	default:
		status.ReasonCode = ReasonVNCNotInstalled
		if status.Reason == "" {
			status.Reason = "主机尚未安装 VNC 服务，可一键安装"
		}
	}
	return status
}

// SweepExpired drops expired sessions, which hold sensitive references.
func (s *RemoteDesktopService) SweepExpired() int { return s.desktop.SweepExpired() }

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
	if errors.Is(err, sql.ErrNoRows) {
		// A host without an Agent has no desktop yet; saying so beats the
		// "request denied" every other error turns into.
		return Capability{Reason: "agent not enrolled"}, nil
	}
	if err != nil {
		return Capability{}, err
	}
	return capabilityFromProtocol(record.Identity.RemoteDesktop), nil
}

// SetTransportStatus wires the live Agent/Relay manager into the status
// service. It is intentionally a tiny interface so the domain service does not
// depend on the tunnel implementation.
func (s *RemoteDesktopService) SetTransportStatus(value interface{ Online(string) bool }) {
	if s != nil {
		s.transport = value
	}
}

func (s *RemoteDesktopService) Status(ctx context.Context, user hosts.User, hostID string, target DesktopTarget) (RemoteDesktopStatus, error) {
	if s == nil || s.hosts == nil || s.agents == nil {
		return RemoteDesktopStatus{}, errors.New("remote desktop service unavailable")
	}
	host, err := s.hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return RemoteDesktopStatus{}, err
	}
	if s.direct != nil && !strings.EqualFold(host.ConnectionMode, "agent") {
		return s.directStatus(ctx, user, host), nil
	}
	if target.Mode == "" {
		target.Mode = TargetLocal
	}
	if target.Mode != TargetLocal && target.Mode != TargetLAN {
		return RemoteDesktopStatus{HostID: hostID, Transport: strings.ToLower(strings.TrimSpace(host.ConnectionMode)), Target: target, State: "blocked", ReasonCode: ReasonTargetInvalid, Reason: "目标模式不符合桌面连接策略", UpdatedAt: time.Now().UTC()}, nil
	}
	// Validate an explicitly requested LAN target before reading the Agent
	// record. This keeps malformed or unsafe destinations actionable even when
	// the host is offline and the capability snapshot is unavailable.
	portExplicit := target.Port > 0
	status := RemoteDesktopStatus{HostID: hostID, Transport: strings.ToLower(strings.TrimSpace(host.ConnectionMode)), Target: target, State: "offline", ReasonCode: ReasonAgentOffline, UpdatedAt: time.Now().UTC()}
	if target.Mode == TargetLocal {
		status.Target.Host = "127.0.0.1"
	}
	if target.Mode == TargetLAN {
		probe := target
		if probe.Port == 0 {
			probe.Port = 5900
		}
		probeProtocol := ProtocolVNC
		if probe.Port == 3389 {
			probeProtocol = ProtocolRDP
		}
		if _, targetErr := ResolveDesktopTarget(ctx, probe, probeProtocol, Capability{}); targetErr != nil {
			status.State = "blocked"
			status.ReasonCode = ReasonTargetInvalid
			status.Reason = "目标地址或端口不符合桌面连接策略"
			return status, nil
		}
	}
	record, readErr := s.agents.ByHost(ctx, hostID)
	if readErr != nil {
		if !portExplicit {
			status.Target.Port = 5900
		}
		return status, nil
	}
	status.AgentOnline = strings.EqualFold(record.Status, "online")
	status.UpdatedAt = record.LastHeartbeat.UTC()
	if status.UpdatedAt.IsZero() {
		status.UpdatedAt = time.Now().UTC()
	}
	status.Revision = status.UpdatedAt.UnixNano()
	if s.transport != nil {
		status.RelayOnline = status.AgentOnline && s.transport.Online(record.AgentID)
	}
	capability := capabilityFromProtocol(record.Identity.RemoteDesktop)
	status.RDP = capability.Protocols[ProtocolRDP]
	status.VNC = capability.Protocols[ProtocolVNC]
	status.RecommendedProtocol = capability.PreferredProtocol
	if status.RecommendedProtocol == "" && target.Mode == TargetLAN {
		status.RecommendedProtocol = ProtocolVNC
	}
	if status.RecommendedProtocol == "" {
		status.RecommendedProtocol = ProtocolVNC
	}
	if target.Port == 3389 {
		status.RecommendedProtocol = ProtocolRDP
	} else if target.Port == 5900 || target.Port == 5901 {
		status.RecommendedProtocol = ProtocolVNC
	}
	if target.Port == 0 {
		target.Port = defaultDesktopPort(status.RecommendedProtocol, capability)
		status.Target.Port = target.Port
	}
	if target.Mode == TargetLAN {
		bound, targetErr := bindDesktopTargetToAuthorizedHost(ctx, target, status.RecommendedProtocol, capability, host, record)
		if targetErr != nil {
			status.State = "blocked"
			status.ReasonCode = ReasonTargetInvalid
			status.Reason = "LAN 桌面目标必须是当前授权主机自身的地址"
			return status, nil
		}
		target = bound
		status.Target = bound
	} else if _, targetErr := ResolveDesktopTarget(ctx, target, status.RecommendedProtocol, capability); targetErr != nil {
		status.State = "blocked"
		status.ReasonCode = ReasonTargetInvalid
		status.Reason = "目标地址或端口不符合桌面连接策略"
		return status, nil
	}
	if !status.AgentOnline {
		status.ReasonCode = ReasonAgentOffline
		status.Reason = "Agent 当前不在线"
		return status, nil
	}
	if !status.RelayOnline {
		status.ReasonCode = ReasonRelayOffline
		status.Reason = "Agent 通道当前不可用"
		return status, nil
	}
	if target.Mode == TargetLAN {
		status.DesktopReady = true
		status.State = "ready"
		status.ReasonCode = ReasonDesktopReady
		status.Reason = "LAN 目标已通过服务端校验"
		return status, nil
	}
	item, supported := capability.Protocols[status.RecommendedProtocol]
	if !supported || !item.Supported {
		status.ReasonCode, status.Reason = capabilityReason(capability, status.RecommendedProtocol)
		return status, nil
	}
	if !item.Listener || !item.ServiceRunning {
		status.ReasonCode = ReasonVNCListenerMissing
		if status.RecommendedProtocol == ProtocolRDP {
			status.ReasonCode = ReasonRDPUnsupported
		}
		status.Reason = item.Reason
		return status, nil
	}
	status.DesktopReady = true
	status.State = "ready"
	status.ReasonCode = ReasonDesktopReady
	status.Reason = "桌面服务已就绪"
	return status, nil
}

func defaultDesktopPort(protocol DesktopProtocol, capability Capability) int {
	if item, ok := capability.Protocols[protocol]; ok && item.Port > 0 {
		return item.Port
	}
	if protocol == ProtocolRDP {
		return 3389
	}
	return 5900
}

func capabilityReason(capability Capability, protocol DesktopProtocol) (string, string) {
	if protocol == ProtocolRDP {
		if item, ok := capability.Protocols[ProtocolRDP]; ok && item.Reason != "" {
			return ReasonRDPUnsupported, item.Reason
		}
		return ReasonRDPUnsupported, "RDP 在当前主机上不可用"
	}
	if item, ok := capability.Protocols[ProtocolVNC]; ok {
		if !item.Installed {
			return ReasonVNCNotInstalled, item.Reason
		}
		if !item.ServiceRunning {
			return ReasonVNCServiceStopped, item.Reason
		}
		if item.Reason != "" {
			return ReasonVNCRFBFailed, item.Reason
		}
	}
	if strings.Contains(strings.ToLower(capability.Reason), "gui") {
		return ReasonNoGUI, capability.Reason
	}
	return ReasonVNCListenerMissing, capability.Reason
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
	return s.ConnectAsWithTarget(ctx, user, hostID, requested, credential, DesktopTarget{Mode: TargetLocal})
}

func (s *RemoteDesktopService) ConnectAsWithTarget(ctx context.Context, user hosts.User, hostID string, requested DesktopProtocol, credential Credential, target DesktopTarget) (Session, error) {
	if s == nil || s.agents == nil || s.hosts == nil {
		return Session{}, ErrUnavailable
	}
	host, err := s.hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return Session{}, err
	}
	if target.Mode != "" && target.Mode != TargetLocal && target.Mode != TargetLAN {
		return Session{}, ErrInvalidTarget
	}
	if s.direct != nil && !strings.EqualFold(host.ConnectionMode, "agent") {
		if target.Mode == TargetLAN {
			return Session{}, ErrInvalidTarget
		}
		capability, probeErr := s.direct.Probe(ctx, user, hostID)
		if probeErr != nil {
			return Session{}, ErrUnavailable
		}
		item := capability.Protocols[ProtocolVNC]
		if !item.Listener {
			return Session{}, ErrUnsupportedProtocol
		}
		session, openErr := s.desktop.OpenWithTarget(ctx, user, hostID, ProtocolVNC, capability, credential, DesktopTarget{Mode: TargetLocal, Port: item.Port})
		if openErr != nil {
			return Session{}, openErr
		}
		return s.desktop.markDirect(session.ID), nil
	}
	// Reject an unsafe LAN destination before checking liveness so callers get
	// a deterministic 400 instead of an offline transport error.
	if target.Mode == TargetLAN {
		probeProtocol := requested
		if probeProtocol == ProtocolAuto {
			probeProtocol = ProtocolVNC
			if target.Port == 3389 {
				probeProtocol = ProtocolRDP
			}
		}
		if _, targetErr := ResolveDesktopTarget(ctx, target, probeProtocol, Capability{}); targetErr != nil {
			return Session{}, targetErr
		}
	}
	record, err := s.agents.ByHost(ctx, hostID)
	if err != nil || !strings.EqualFold(record.Status, "online") {
		return Session{}, ErrUnavailable
	}
	if s.transport != nil && !s.transport.Online(record.AgentID) {
		return Session{}, ErrUnavailable
	}
	capability := capabilityFromProtocol(record.Identity.RemoteDesktop)
	if target.Mode == TargetLAN && requested == ProtocolAuto {
		if target.Port == 3389 {
			capability.PreferredProtocol = ProtocolRDP
		} else {
			capability.PreferredProtocol = ProtocolVNC
		}
	}
	if target.Mode == TargetLAN {
		protocol := requested
		if protocol == ProtocolAuto {
			protocol = capability.PreferredProtocol
		}
		bound, targetErr := bindDesktopTargetToAuthorizedHost(ctx, target, protocol, capability, host, record)
		if targetErr != nil {
			return Session{}, ErrInvalidTarget
		}
		target = bound
	}
	return s.desktop.OpenWithTarget(ctx, user, hostID, requested, capability, credential, target)
}

// bindDesktopTargetToAuthorizedHost prevents an authorized Agent from being
// used as a pivot into another private-network desktop. LAN mode remains useful
// for a host reached through one of its reported interfaces, but the resolved
// destination must match the authorized host record or that host's Agent IPs.
// The returned address is pinned to an IP so the Agent never resolves a second
// time after this authorization check.
func bindDesktopTargetToAuthorizedHost(ctx context.Context, target DesktopTarget, protocol DesktopProtocol, capability Capability, host hosts.Host, record agent.Record) (DesktopTarget, error) {
	if target.Mode != TargetLAN {
		return target, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	resolved, err := ResolveDesktopTarget(ctx, target, protocol, capability)
	if err != nil {
		return DesktopTarget{}, ErrInvalidTarget
	}
	resolvedHost, port, err := parseTarget(resolved)
	if err != nil {
		return DesktopTarget{}, ErrInvalidTarget
	}
	resolvedAddress, err := netip.ParseAddr(resolvedHost)
	if err != nil {
		return DesktopTarget{}, ErrInvalidTarget
	}
	resolvedAddress = resolvedAddress.Unmap()

	lookupCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for _, raw := range agentIdentityAddresses(record) {
		if address, ok := desktopIPAddress(raw); ok && address == resolvedAddress {
			target.Host = resolvedAddress.String()
			target.Port = port
			return target, nil
		}
	}
	for _, address := range desktopAddressCandidates(lookupCtx, host.Address) {
		if address.Unmap() == resolvedAddress {
			target.Host = resolvedAddress.String()
			target.Port = port
			return target, nil
		}
	}
	return DesktopTarget{}, ErrInvalidTarget
}

func agentIdentityAddresses(record agent.Record) []string {
	addresses := make([]string, 0, len(record.Identity.IPs))
	for _, item := range record.Identity.IPs {
		addresses = append(addresses, item.Address)
	}
	return addresses
}

func desktopAddressCandidates(ctx context.Context, raw string) []netip.Addr {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if host, _, err := net.SplitHostPort(raw); err == nil {
		raw = host
	}
	raw = strings.TrimPrefix(strings.TrimSuffix(raw, "]"), "[")
	if address, ok := desktopIPAddress(raw); ok {
		return []netip.Addr{address}
	}
	if strings.ContainsAny(raw, " /\\?#@\r\n\t") {
		return nil
	}
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", raw)
	if err != nil {
		return nil
	}
	for index := range addresses {
		addresses[index] = addresses[index].Unmap()
	}
	return addresses
}

func desktopIPAddress(raw string) (netip.Addr, bool) {
	if prefix, err := netip.ParsePrefix(raw); err == nil {
		return prefix.Addr().Unmap(), true
	}
	if address, err := netip.ParseAddr(raw); err == nil {
		return address.Unmap(), true
	}
	return netip.Addr{}, false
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

// TakeCredential hands an RDP session's credential to the browser RDP bridge once.
func (s *RemoteDesktopService) TakeCredential(userID, id string) Credential {
	if s == nil || s.desktop == nil {
		return Credential{}
	}
	return s.desktop.TakeCredential(userID, id)
}

// Activate marks a desktop session connected.
func (s *RemoteDesktopService) Activate(userID, id string) {
	if s != nil && s.desktop != nil {
		s.desktop.Activate(userID, id)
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
	if s.direct != nil {
		if host, err := s.hosts.AuthorizeHost(user, hostID); err == nil && !strings.EqualFold(host.ConnectionMode, "agent") {
			return ProvisionResult{State: "use_direct_provision", Message: "Direct SSH hosts are provisioned with ProvisionDirect"}, ErrProvisionUnavailable
		}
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

// ProvisionDirect installs and starts a localhost-only VNC server on a Direct
// SSH host. It runs asynchronously; Status reports progress.
func (s *RemoteDesktopService) ProvisionDirect(ctx context.Context, user hosts.User, hostID string, request DirectProvisionRequest) (ProvisionResult, error) {
	if s == nil || s.direct == nil || s.hosts == nil {
		return ProvisionResult{State: "unsupported"}, ErrProvisionUnavailable
	}
	host, err := s.hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return ProvisionResult{}, err
	}
	if strings.EqualFold(host.ConnectionMode, "agent") {
		return ProvisionResult{State: "agent_host", Message: "Agent hosts run unprivileged; install a VNC server on the host itself"}, ErrProvisionUnavailable
	}
	if length := len(request.Password); length < 6 || length > 8 {
		return ProvisionResult{State: "password_required", Message: ErrProvisionPassword.Error()}, ErrProvisionPassword
	}
	if err := s.direct.Provision(ctx, user, hostID, request); err != nil {
		return ProvisionResult{State: "failed", Message: err.Error()}, err
	}
	return ProvisionResult{State: "started", Message: "VNC installation started"}, nil
}
