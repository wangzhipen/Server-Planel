// Package hostconnection provides the single transport boundary used by V8
// remote features. It combines the reusable SSH connector with the Agent
// session/tunnel managers and keeps a small, secret-free host state snapshot.
package hostconnection

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"golang.org/x/crypto/ssh"
)

var (
	ErrUnavailable = errors.New("host connection manager is unavailable")
	ErrAgentClosed = errors.New("agent channel closed")
)

// Status is intentionally small and stable because it is consumed by UI
// status badges and diagnostics. It never contains credentials or command
// output.
type Status string

const (
	Online   Status = "ONLINE"
	Degraded Status = "DEGRADED"
	Offline  Status = "OFFLINE"
)

// Snapshot describes the last observed transport state for one host. A zero
// snapshot means the host has not been observed by this process yet.
type Snapshot struct {
	HostID          string        `json:"hostId"`
	Status          Status        `json:"status"`
	AgentStatus     Status        `json:"agentStatus"`
	SSHStatus       Status        `json:"sshStatus"`
	AgentID         string        `json:"agentId,omitempty"`
	LatencyMS       int64         `json:"latencyMs,omitempty"`
	LastSuccessAt   time.Time     `json:"lastSuccessAt,omitempty"`
	LastFailureAt   time.Time     `json:"lastFailureAt,omitempty"`
	UpdatedAt       time.Time     `json:"updatedAt"`
	LastErrorCode   string        `json:"lastErrorCode,omitempty"`
	ConnectionPath  string        `json:"connectionPath,omitempty"`
	Transport       TransportKind `json:"transport,omitempty"`
	RelayNode       string        `json:"relayNode,omitempty"`
	LastHeartbeatAt time.Time     `json:"lastHeartbeatAt,omitempty"`
	Generation      uint64        `json:"generation,omitempty"`
	FallbackReason  string        `json:"fallbackReason,omitempty"`
}

// Manager is the only transport seam required by long-lived V8 channels.
// Connect satisfies remote.Connector so terminal and Direct Files can share
// the SSH pool without knowing how pooling is implemented. Agent operations
// remain explicitly session-bound and therefore preserve host/user checks in
// agentsession.Manager.
type Manager struct {
	SSH      remote.Connector
	Sessions *agentsession.Manager
	Tunnel   *agenttunnel.Manager
	// Hosts and Direct are configured once during panel bootstrap.  They keep
	// host mode, authorization and credential resolution behind this module so
	// terminal/files callers cannot make their own Agent-versus-SSH decision.
	Hosts interface {
		AuthorizeHost(hosts.User, string) (hosts.Host, error)
	}
	Direct *remote.DirectResolver
	// Connectivity and Leases are the shared decision/state seams for new V8
	// remote channels. Existing SSH and Agent fields remain for compatibility
	// with the mature handlers, while callers converge on this Manager.
	Connectivity *AgentConnectionManager
	Leases       *LeaseManager

	mu           sync.RWMutex
	states       map[string]Snapshot
	agentHosts   map[string]string
	onDisconnect func(string)
}

// HostContext is the secret-free result of the one authoritative host
// selection.  It deliberately exposes no credentials or Agent internals.
type HostContext struct {
	HostID         string
	ConnectionMode string
	Transport      TransportKind
}

func New(sshConnector remote.Connector, sessions *agentsession.Manager, tunnel *agenttunnel.Manager) *Manager {
	m := &Manager{SSH: sshConnector, Sessions: sessions, Tunnel: tunnel, Connectivity: NewAgentConnectionManager(), Leases: NewLeaseManager(LeaseLimits{}), states: map[string]Snapshot{}, agentHosts: map[string]string{}}
	if tunnel != nil {
		tunnel.SetStateHandler(func(agentID, hostID string, online bool) {
			m.ObserveAgent(hostID, agentID, online, 0, nil)
		})
	}
	return m
}

// ConfigureHostAccess binds the manager to the same resolver used by V8
// handlers.  Keeping it explicit preserves the lightweight test constructor.
func (m *Manager) ConfigureHostAccess(resolver interface {
	AuthorizeHost(hosts.User, string) (hosts.Host, error)
}, direct *remote.DirectResolver) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.Hosts, m.Direct = resolver, direct
	m.mu.Unlock()
}

// Select authorizes the user and selects the only configured transport for a
// host.  It never probes or falls back: a direct host cannot silently become
// an Agent host (and vice versa), which prevents repeated write operations on
// an ambiguous transport.
func (m *Manager) Select(ctx context.Context, user hosts.User, hostID string) (HostContext, error) {
	if err := ctx.Err(); err != nil {
		return HostContext{}, err
	}
	if m == nil {
		return HostContext{}, ErrUnavailable
	}
	m.mu.RLock()
	resolver := m.Hosts
	m.mu.RUnlock()
	if resolver == nil {
		return HostContext{}, ErrUnavailable
	}
	host, err := resolver.AuthorizeHost(user, hostID)
	if err != nil {
		return HostContext{}, err
	}
	context := HostContext{HostID: host.ID, ConnectionMode: host.ConnectionMode}
	switch host.ConnectionMode {
	case "agent":
		context.Transport = TransportDirectAgent
	case "direct":
		context.Transport = TransportDirectSSH
	default:
		return HostContext{}, remote.ErrDirectModeInvalid
	}
	return context, nil
}

// ConnectDirect resolves an authorized Direct SSH connection and records its
// outcome.  Direct terminal and SFTP share this operation rather than each
// resolving credentials and choosing the transport independently.
func (m *Manager) ConnectDirect(ctx context.Context, user hosts.User, hostID string, hostKeyCallback ssh.HostKeyCallback) (*remote.SSHConnection, error) {
	if _, err := m.Select(ctx, user, hostID); err != nil {
		return nil, err
	}
	m.mu.RLock()
	direct := m.Direct
	m.mu.RUnlock()
	if direct == nil {
		return nil, ErrUnavailable
	}
	connection, err := direct.Resolve(ctx, user, hostID)
	if err != nil {
		return nil, err
	}
	return m.Connect(ctx, connection, hostKeyCallback)
}

// TransportPlan is the single plan entry point for terminal, files, desktop
// and TCP callers. It records the decision without probing or opening a
// second connection; execution remains owned by the selected channel layer.
func (m *Manager) TransportPlan(hostID string, directAgent, directSSH bool, relayEndpoints []string) (TransportPlan, error) {
	if m == nil || m.Connectivity == nil {
		return TransportPlan{}, ErrUnavailable
	}
	return m.Connectivity.Plan(hostID, directAgent, directSSH, relayEndpoints)
}

// AcquireLease reserves a bounded, user/host/Agent-owned tunnel before any
// transport is opened. Handlers can release it on failure or heartbeat it
// while the underlying session is active.
func (m *Manager) AcquireLease(ctx context.Context, userID, hostID, agentID, channelType, target string, transport TransportKind) (TunnelLease, error) {
	if m == nil || m.Leases == nil {
		return TunnelLease{}, ErrUnavailable
	}
	return m.Leases.Acquire(ctx, userID, hostID, agentID, channelType, target, transport)
}

func (m *Manager) CloseLease(userID, sessionID string) error {
	if m == nil || m.Leases == nil {
		return ErrUnavailable
	}
	return m.Leases.Close(userID, sessionID)
}

// Connect delegates to the configured SSH connector and records only timing
// and outcome. The returned connection remains owned by the caller.
func (m *Manager) Connect(ctx context.Context, connection remote.Connection, hostKeyCallback ssh.HostKeyCallback) (*remote.SSHConnection, error) {
	if m == nil || m.SSH == nil {
		return nil, ErrUnavailable
	}
	started := time.Now()
	connected, err := m.SSH.Connect(ctx, connection, hostKeyCallback)
	m.recordSSH(connection.HostID, time.Since(started), err)
	return connected, err
}

// OpenAgent authorizes and opens one multiplexed Agent channel. The caller
// must close the returned channel/session using CloseAgent when finished.
// OpenAgent opens an Agent session; configure runs before the open frame is
// sent so purpose-specific targets travel with it.
func (m *Manager) OpenAgent(ctx context.Context, user hosts.User, hostID string, purpose agentsession.Purpose, configure ...func(*agentsession.Session)) (agentsession.Session, *agenttunnel.Channel, error) {
	if m == nil || m.Sessions == nil || m.Tunnel == nil {
		return agentsession.Session{}, nil, ErrUnavailable
	}
	started := time.Now()
	session, err := m.Sessions.Open(ctx, user, hostID, purpose)
	if err != nil {
		m.recordAgent(hostID, "", time.Since(started), false, err)
		return agentsession.Session{}, nil, err
	}
	m.mu.Lock()
	m.agentHosts[session.AgentID] = hostID
	m.mu.Unlock()
	for _, apply := range configure {
		apply(&session)
	}
	channel, err := m.Tunnel.OpenContext(ctx, session)
	if err != nil {
		m.Sessions.Close(session.ID)
		m.recordAgent(hostID, session.AgentID, time.Since(started), false, err)
		return agentsession.Session{}, nil, err
	}
	m.recordAgent(hostID, session.AgentID, time.Since(started), true, nil)
	if channel.IsRelay() {
		m.recordRelay(hostID, session.AgentID, channel)
	}
	return session, channel, nil
}

func (m *Manager) CloseAgent(sessionID string) {
	if m == nil {
		return
	}
	if m.Tunnel != nil {
		m.Tunnel.Close(sessionID)
	}
	if m.Sessions != nil {
		m.Sessions.Close(sessionID)
	}
}

// ObserveAgent records heartbeat/tunnel state without probing the host. This
// is used by the existing liveness and Agent admission paths, so page modules
// can consume one consistent snapshot instead of opening duplicate checks.
func (m *Manager) ObserveAgent(hostID, agentID string, online bool, latency time.Duration, cause error) {
	if online {
		m.recordAgent(hostID, agentID, latency, true, nil)
		return
	}
	m.recordAgent(hostID, agentID, latency, false, cause)
}

func (m *Manager) Snapshot(hostID string) Snapshot {
	if m == nil {
		return Snapshot{}
	}
	m.mu.RLock()
	value := m.states[hostID]
	m.mu.RUnlock()
	return value
}

func (m *Manager) Snapshots() []Snapshot {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	result := make([]Snapshot, 0, len(m.states))
	for _, value := range m.states {
		result = append(result, value)
	}
	m.mu.RUnlock()
	return result
}

// SetDisconnectHandler chains the existing transfer interruption callback to
// the unified state recorder. The callback receives the Agent ID, matching the
// agenttunnel contract.
func (m *Manager) SetDisconnectHandler(handler func(string)) {
	if m == nil || m.Tunnel == nil {
		return
	}
	m.mu.Lock()
	m.onDisconnect = handler
	m.mu.Unlock()
	m.Tunnel.SetDisconnectHandler(func(agentID string) {
		m.mu.RLock()
		hostID := m.agentHosts[agentID]
		callback := m.onDisconnect
		m.mu.RUnlock()
		if hostID != "" {
			m.ObserveAgent(hostID, agentID, false, 0, ErrAgentClosed)
		}
		if callback != nil {
			callback(agentID)
		}
	})
}

func (m *Manager) recordSSH(hostID string, latency time.Duration, err error) {
	if hostID == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	value := m.states[hostID]
	value.HostID = hostID
	value.SSHStatus = Online
	value.UpdatedAt = time.Now().UTC()
	value.LatencyMS = latency.Milliseconds()
	if err != nil {
		value.SSHStatus = Offline
		value.LastFailureAt = value.UpdatedAt
		value.LastErrorCode = transportError(err)
	} else {
		value.LastSuccessAt = value.UpdatedAt
		value.LastErrorCode = ""
	}
	value.Status = combine(value.AgentStatus, value.SSHStatus)
	m.states[hostID] = value
}

func (m *Manager) recordAgent(hostID, agentID string, latency time.Duration, online bool, err error) {
	if hostID == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if agentID != "" {
		m.agentHosts[agentID] = hostID
	}
	value := m.states[hostID]
	value.HostID = hostID
	if agentID != "" {
		value.AgentID = agentID
	}
	if online {
		value.AgentStatus = Online
		value.ConnectionPath = "agent"
		value.Transport = TransportDirectAgent
		value.LastSuccessAt = time.Now().UTC()
		value.LastErrorCode = ""
	} else {
		value.AgentStatus = Offline
		value.LastFailureAt = time.Now().UTC()
		value.LastErrorCode = transportError(err)
	}
	value.UpdatedAt = time.Now().UTC()
	if latency > 0 {
		value.LatencyMS = latency.Milliseconds()
	}
	value.Status = combine(value.AgentStatus, value.SSHStatus)
	m.states[hostID] = value
}

func (m *Manager) recordRelay(hostID, agentID string, channel *agenttunnel.Channel) {
	if hostID == "" || channel == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	value := m.states[hostID]
	value.HostID, value.AgentID = hostID, agentID
	value.AgentStatus, value.Status = Online, combine(Online, value.SSHStatus)
	value.ConnectionPath, value.Transport = "relay", TransportRelayWSS
	value.LastHeartbeatAt, value.UpdatedAt = time.Now().UTC(), time.Now().UTC()
	m.states[hostID] = value
}

func combine(agentStatus, sshStatus Status) Status {
	if agentStatus == Online || sshStatus == Online {
		if agentStatus == Offline || sshStatus == Offline {
			return Degraded
		}
		return Online
	}
	if agentStatus == Offline || sshStatus == Offline {
		return Offline
	}
	return Degraded
}

func transportError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	return "transport_error"
}
