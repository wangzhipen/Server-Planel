package hostconnection

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"math"
	"sort"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/remote"
)

type TransportKind string

const (
	TransportDirectAgent TransportKind = "direct-agent"
	TransportRelayWSS    TransportKind = "relay-wss"
	TransportRelayHTTPS  TransportKind = "relay-https"
	TransportHTTPSStream TransportKind = "https-stream"
	TransportDirectSSH   TransportKind = "direct-ssh"
	TransportSystemProxy TransportKind = "system-proxy"
)

type TransportPlan struct {
	HostID        string          `json:"hostId"`
	Candidates    []TransportKind `json:"candidates"`
	RelayNodes    []RelayNode     `json:"relayNodes,omitempty"`
	Selected      TransportKind   `json:"selected,omitempty"`
	LastErrorCode string          `json:"lastErrorCode,omitempty"`
}

type RelayNode struct {
	NodeID string `json:"nodeId,omitempty"`
	URL    string `json:"url"`
}

// BuildTransportPlan centralizes the only ordering allowed by V8. Direct
// Agent is preferred, followed by relay transports, then HTTPS streaming and
// finally Direct SSH. A caller may select the first candidate that succeeds;
// it must never invent a new transport.
func BuildTransportPlan(hostID string, directAgent, directSSH bool, relayEndpoints []string) (TransportPlan, error) {
	if hostID == "" {
		return TransportPlan{}, errors.New("host id is required")
	}
	plan := TransportPlan{HostID: hostID, Candidates: []TransportKind{}, RelayNodes: []RelayNode{}}
	if directAgent {
		plan.Candidates = append(plan.Candidates, TransportDirectAgent)
	}
	for index, endpoint := range relayEndpoints {
		parsed, err := remote.ValidateRelayEndpoint(endpoint)
		if err != nil {
			return TransportPlan{}, err
		}
		nodeID := parsed.Host
		if nodeID == "" {
			nodeID = "relay-" + string(rune('a'+index))
		}
		plan.RelayNodes = append(plan.RelayNodes, RelayNode{NodeID: nodeID, URL: parsed.String()})
		plan.Candidates = append(plan.Candidates, TransportRelayWSS, TransportRelayHTTPS)
	}
	if len(relayEndpoints) > 0 {
		plan.Candidates = append(plan.Candidates, TransportHTTPSStream)
	}
	if directSSH {
		plan.Candidates = append(plan.Candidates, TransportDirectSSH)
	}
	return plan, nil
}

// AgentConnectionManager is the decision-only seam used by terminal/files/
// operations. It does not perform a second health probe, so a page cannot
// create duplicate tunnels or race a newer connection state.
type AgentConnectionManager struct {
	mu       sync.RWMutex
	plans    map[string]TransportPlan
	selectFn func(string, TransportPlan) (TransportKind, error)
}

func NewAgentConnectionManager() *AgentConnectionManager {
	return &AgentConnectionManager{plans: map[string]TransportPlan{}}
}

func (m *AgentConnectionManager) SetSelector(selector func(string, TransportPlan) (TransportKind, error)) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.selectFn = selector
	m.mu.Unlock()
}

func (m *AgentConnectionManager) Plan(hostID string, directAgent, directSSH bool, relayEndpoints []string) (TransportPlan, error) {
	plan, err := BuildTransportPlan(hostID, directAgent, directSSH, relayEndpoints)
	if err != nil {
		return TransportPlan{}, err
	}
	m.mu.Lock()
	m.plans[hostID] = plan
	selector := m.selectFn
	m.mu.Unlock()
	if selector != nil {
		selected, selectErr := selector(hostID, plan)
		if selectErr != nil {
			return plan, selectErr
		}
		plan.Selected = selected
		m.mu.Lock()
		m.plans[hostID] = plan
		m.mu.Unlock()
	}
	return plan, nil
}

func (m *AgentConnectionManager) Snapshot(hostID string) TransportPlan {
	if m == nil {
		return TransportPlan{}
	}
	m.mu.RLock()
	plan := m.plans[hostID]
	m.mu.RUnlock()
	plan.Candidates = append([]TransportKind(nil), plan.Candidates...)
	plan.RelayNodes = append([]RelayNode(nil), plan.RelayNodes...)
	return plan
}

type LeaseState string

const (
	LeaseIdle         LeaseState = "IDLE"
	LeaseConnecting   LeaseState = "CONNECTING"
	LeaseOnline       LeaseState = "ONLINE"
	LeaseFallback     LeaseState = "FALLBACK"
	LeaseReconnecting LeaseState = "RECONNECTING"
	LeaseDegraded     LeaseState = "DEGRADED"
	LeaseClosed       LeaseState = "CLOSED"
	LeaseFailed       LeaseState = "FAILED"
)

type TunnelLease struct {
	SessionID       string        `json:"sessionId"`
	TunnelID        string        `json:"tunnelId"`
	UserID          string        `json:"userId"`
	HostID          string        `json:"hostId"`
	AgentID         string        `json:"agentId,omitempty"`
	ChannelType     string        `json:"channelType"`
	Target          string        `json:"target,omitempty"`
	Transport       TransportKind `json:"transport"`
	State           LeaseState    `json:"state"`
	Generation      uint64        `json:"generation"`
	CreatedAt       time.Time     `json:"createdAt"`
	ExpiresAt       time.Time     `json:"expiresAt"`
	LastActivityAt  time.Time     `json:"lastActivityAt"`
	LastHeartbeatAt time.Time     `json:"lastHeartbeatAt"`
	RXBytes         uint64        `json:"rxBytes"`
	TXBytes         uint64        `json:"txBytes"`
}

type LeaseLimits struct {
	IdleTimeout time.Duration
	MaxLifetime time.Duration
	PerUser     int
	PerHost     int
	PerAgent    int
	PerRelay    int
}

var (
	ErrLeaseNotFound = errors.New("tunnel lease is unavailable")
	ErrLeaseDenied   = errors.New("tunnel lease ownership denied")
	ErrLeaseLimit    = errors.New("tunnel session limit reached")
	ErrLeaseState    = errors.New("invalid tunnel lease state transition")
)

type LeaseManager struct {
	mu             sync.Mutex
	limits         LeaseLimits
	now            func() time.Time
	nextGeneration map[string]uint64
	leases         map[string]TunnelLease
}

func NewLeaseManager(limits LeaseLimits) *LeaseManager {
	if limits.IdleTimeout <= 0 {
		limits.IdleTimeout = 10 * time.Minute
	}
	if limits.MaxLifetime <= 0 {
		limits.MaxLifetime = 30 * time.Minute
	}
	if limits.PerUser <= 0 {
		limits.PerUser = 8
	}
	if limits.PerHost <= 0 {
		limits.PerHost = 16
	}
	if limits.PerAgent <= 0 {
		limits.PerAgent = 32
	}
	if limits.PerRelay <= 0 {
		limits.PerRelay = 128
	}
	return &LeaseManager{limits: limits, now: time.Now, nextGeneration: map[string]uint64{}, leases: map[string]TunnelLease{}}
}

func (m *LeaseManager) Acquire(ctx context.Context, userID, hostID, agentID, channelType, target string, transport TransportKind) (TunnelLease, error) {
	if err := ctx.Err(); err != nil {
		return TunnelLease{}, err
	}
	if m == nil || userID == "" || hostID == "" || channelType == "" || transport == "" {
		return TunnelLease{}, ErrLeaseDenied
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sweepLocked(m.now())
	if m.countLocked(func(item TunnelLease) bool { return item.UserID == userID }) >= m.limits.PerUser ||
		m.countLocked(func(item TunnelLease) bool { return item.HostID == hostID }) >= m.limits.PerHost ||
		(agentID != "" && m.countLocked(func(item TunnelLease) bool { return item.AgentID == agentID }) >= m.limits.PerAgent) {
		return TunnelLease{}, ErrLeaseLimit
	}
	now := m.now().UTC()
	key := hostID + "\x00" + agentID
	m.nextGeneration[key]++
	sessionID, err := leaseID()
	if err != nil {
		return TunnelLease{}, err
	}
	tunnelID, err := leaseID()
	if err != nil {
		return TunnelLease{}, err
	}
	lease := TunnelLease{SessionID: sessionID, TunnelID: tunnelID, UserID: userID, HostID: hostID, AgentID: agentID, ChannelType: channelType, Target: target, Transport: transport, State: LeaseConnecting, Generation: m.nextGeneration[key], CreatedAt: now, LastActivityAt: now, LastHeartbeatAt: now, ExpiresAt: now.Add(m.limits.MaxLifetime)}
	m.leases[sessionID] = lease
	return lease, nil
}

func (m *LeaseManager) Get(userID, sessionID string) (TunnelLease, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	lease, ok := m.leases[sessionID]
	if !ok {
		return TunnelLease{}, ErrLeaseNotFound
	}
	if lease.UserID != userID {
		return TunnelLease{}, ErrLeaseDenied
	}
	if m.expiredLocked(lease, m.now()) {
		delete(m.leases, sessionID)
		return TunnelLease{}, ErrLeaseNotFound
	}
	return lease, nil
}

func (m *LeaseManager) Heartbeat(userID, sessionID string, rx, tx uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	lease, ok := m.leases[sessionID]
	if !ok {
		return ErrLeaseNotFound
	}
	if lease.UserID != userID {
		return ErrLeaseDenied
	}
	if m.expiredLocked(lease, m.now()) {
		delete(m.leases, sessionID)
		return ErrLeaseNotFound
	}
	lease.LastActivityAt = m.now().UTC()
	lease.LastHeartbeatAt = lease.LastActivityAt
	lease.RXBytes += rx
	lease.TXBytes += tx
	m.leases[sessionID] = lease
	return nil
}

func (m *LeaseManager) Transition(userID, sessionID string, next LeaseState) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	lease, ok := m.leases[sessionID]
	if !ok {
		return ErrLeaseNotFound
	}
	if lease.UserID != userID {
		return ErrLeaseDenied
	}
	if !validLeaseTransition(lease.State, next) {
		return ErrLeaseState
	}
	lease.State = next
	lease.LastActivityAt = m.now().UTC()
	m.leases[sessionID] = lease
	return nil
}

func (m *LeaseManager) Close(userID, sessionID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	lease, ok := m.leases[sessionID]
	if !ok {
		return ErrLeaseNotFound
	}
	if lease.UserID != userID {
		return ErrLeaseDenied
	}
	delete(m.leases, sessionID)
	return nil
}

// CloseGeneration closes a stale connection only when it still owns the
// current generation. A delayed generation-1 close therefore cannot mark the
// generation-2 session offline.
func (m *LeaseManager) CloseGeneration(hostID, agentID string, generation uint64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	changed := false
	for id, lease := range m.leases {
		if lease.HostID == hostID && lease.AgentID == agentID && lease.Generation == generation {
			delete(m.leases, id)
			changed = true
		}
	}
	return changed
}

func (m *LeaseManager) Sweep() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sweepLocked(m.now())
}

func (m *LeaseManager) Snapshot() []TunnelLease {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sweepLocked(m.now())
	result := make([]TunnelLease, 0, len(m.leases))
	for _, lease := range m.leases {
		result = append(result, lease)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].SessionID < result[j].SessionID })
	return result
}

func (m *LeaseManager) countLocked(predicate func(TunnelLease) bool) int {
	count := 0
	for _, item := range m.leases {
		if predicate(item) {
			count++
		}
	}
	return count
}
func (m *LeaseManager) expiredLocked(lease TunnelLease, now time.Time) bool {
	return !now.Before(lease.ExpiresAt) || now.Sub(lease.LastActivityAt) > m.limits.IdleTimeout
}
func (m *LeaseManager) sweepLocked(now time.Time) int {
	removed := 0
	for id, lease := range m.leases {
		if m.expiredLocked(lease, now) {
			delete(m.leases, id)
			removed++
		}
	}
	return removed
}

func validLeaseTransition(from, to LeaseState) bool {
	if from == to {
		return true
	}
	switch from {
	case LeaseIdle:
		return to == LeaseConnecting || to == LeaseClosed || to == LeaseFailed
	case LeaseConnecting:
		return to == LeaseOnline || to == LeaseFallback || to == LeaseFailed || to == LeaseClosed
	case LeaseOnline:
		return to == LeaseDegraded || to == LeaseReconnecting || to == LeaseClosed || to == LeaseFailed
	case LeaseFallback:
		return to == LeaseOnline || to == LeaseReconnecting || to == LeaseFailed || to == LeaseClosed
	case LeaseReconnecting:
		return to == LeaseOnline || to == LeaseFallback || to == LeaseFailed || to == LeaseClosed
	case LeaseDegraded:
		return to == LeaseOnline || to == LeaseReconnecting || to == LeaseClosed || to == LeaseFailed
	case LeaseClosed, LeaseFailed:
		return false
	default:
		return false
	}
}

func leaseID() (string, error) {
	raw := make([]byte, 18)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// Backoff produces bounded exponential delays with deterministic injectable
// jitter. The default source is math/rand-free so it is safe in Agent startup
// code; tests can supply a fixed value.
type Backoff struct {
	Base, Max time.Duration
	Jitter    func() float64
}

func (b Backoff) Delay(attempt int) time.Duration {
	if attempt < 0 {
		attempt = 0
	}
	if b.Base <= 0 {
		b.Base = time.Second
	}
	if b.Max <= 0 {
		b.Max = 30 * time.Second
	}
	delay := float64(b.Base) * math.Pow(2, float64(attempt))
	if delay > float64(b.Max) {
		delay = float64(b.Max)
	}
	jitter := 0.0
	if b.Jitter != nil {
		jitter = b.Jitter()
		if jitter < -1 {
			jitter = -1
		}
		if jitter > 1 {
			jitter = 1
		}
	}
	delay *= 1 + jitter*0.25
	if delay < float64(b.Base)/2 {
		delay = float64(b.Base) / 2
	}
	if delay > float64(b.Max) {
		delay = float64(b.Max)
	}
	return time.Duration(delay)
}
