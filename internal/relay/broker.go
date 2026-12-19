// Package relay contains the stateful, transport-neutral core of the V8
// outbound Relay. It intentionally owns routing and leases only: users,
// Hosts, Tasks and software truth remain in Panel services.
package relay

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostconnection"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
)

type Actor string

const (
	ActorPanel Actor = "panel"
	ActorAgent Actor = "agent"
)

type Registration struct {
	AgentID              string
	HostID               string
	MachineID            string
	NodeID               string
	Credential           string
	Audience             string
	Scope                string
	Revoked              bool
	Generation           uint64
	CredentialGeneration uint64
	LastSeenAt           time.Time
}

type Endpoint struct {
	NodeID string
	URL    string
}

type Session struct {
	SessionID            string                       `json:"sessionId"`
	TunnelID             string                       `json:"tunnelId"`
	Generation           uint64                       `json:"generation,omitempty"`
	UserID               string                       `json:"userId"`
	HostID               string                       `json:"hostId"`
	AgentID              string                       `json:"agentId"`
	ChannelType          string                       `json:"channelType"`
	Target               string                       `json:"target,omitempty"`
	Transport            hostconnection.TransportKind `json:"transport"`
	RelayNodeID          string                       `json:"relayNodeId"`
	ConnectionGeneration uint64                       `json:"connectionGeneration"`
	State                hostconnection.LeaseState    `json:"state"`
	CreatedAt            time.Time                    `json:"createdAt"`
	ExpiresAt            time.Time                    `json:"expiresAt"`
	LastActivityAt       time.Time                    `json:"lastActivityAt"`
	LastHeartbeatAt      time.Time                    `json:"lastHeartbeatAt"`
	RXBytes              uint64                       `json:"rxBytes"`
	TXBytes              uint64                       `json:"txBytes"`
}

type Limits struct {
	IdleTimeout time.Duration
	MaxLifetime time.Duration
	PerUser     int
	PerHost     int
	PerAgent    int
	PerRelay    int
	QueueSize   int
	MaxBytes    uint64
}

var (
	ErrInvalidRegistration = errors.New("relay registration is invalid")
	ErrDuplicateIdentity   = errors.New("DUPLICATE_DEVICE_IDENTITY")
	ErrCredentialRejected  = errors.New("relay credential rejected")
	ErrRevoked             = errors.New("relay device is revoked")
	ErrRelayUnavailable    = errors.New("relay agent is unavailable")
	ErrSessionOwnership    = errors.New("relay session ownership denied")
	ErrSessionLimit        = errors.New("relay session limit reached")
	ErrSessionExpired      = errors.New("relay session expired")
	ErrFlowControl         = errors.New("relay flow control limit reached")
)

type Broker struct {
	mu            sync.Mutex
	limits        Limits
	now           func() time.Time
	policy        remote.TargetPolicy
	agents        map[string]*agentState
	sessions      map[string]*sessionState
	gen           map[string]uint64
	endpoints     []Endpoint
	credentialKey []byte
}

type agentState struct {
	registration         Registration
	credentialHash       [32]byte
	signedCredential     bool
	credentialGeneration uint64
	credentialNonce      string
	online               bool
	generation           uint64
}

type sessionState struct {
	session      Session
	panelToAgent *WeightedPriorityQueue
	agentToPanel *WeightedPriorityQueue
	closed       chan struct{}
	closeOnce    sync.Once
}

const desktopQueueSize = 256

func NewBroker(limits Limits, policy remote.TargetPolicy, endpoints []Endpoint) (*Broker, error) {
	if limits.IdleTimeout <= 0 {
		limits.IdleTimeout = 10 * time.Minute
	}
	if limits.MaxLifetime <= 0 {
		// Sessions end when idle (IdleTimeout, refreshed by heartbeats);
		// a 30-minute hard cap cut working terminals and long transfers.
		limits.MaxLifetime = 24 * time.Hour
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
	if limits.QueueSize <= 0 {
		limits.QueueSize = 64
	}
	if limits.MaxBytes == 0 {
		limits.MaxBytes = 1 << 30
	}
	for _, endpoint := range endpoints {
		if _, err := remote.ValidateRelayEndpoint(endpoint.URL); err != nil {
			return nil, err
		}
		if endpoint.NodeID == "" {
			return nil, errors.New("relay endpoint node id is required")
		}
	}
	return &Broker{limits: limits, now: time.Now, policy: policy, agents: map[string]*agentState{}, sessions: map[string]*sessionState{}, gen: map[string]uint64{}, endpoints: append([]Endpoint(nil), endpoints...)}, nil
}

// NewBrokerWithCredentialKey configures a deterministic signing root for a
// Relay process. It is used by production startup and restart-continuity
// tests; the key itself never leaves the process.
func NewBrokerWithCredentialKey(limits Limits, policy remote.TargetPolicy, endpoints []Endpoint, key []byte) (*Broker, error) {
	b, err := NewBroker(limits, policy, endpoints)
	if err != nil {
		return nil, err
	}
	if err := b.SetCredentialKey(key); err != nil {
		return nil, err
	}
	return b, nil
}

// SetCredentialKey sets the restart-stable HMAC root derived from the Panel's
// protected credential. A test broker may leave it unset and receive a
// process-local random key when it first issues a signed credential.
func (b *Broker) SetCredentialKey(key []byte) error {
	if b == nil || len(key) < 32 {
		return ErrCredentialMalformed
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.credentialKey) > 0 {
		if subtle.ConstantTimeCompare(b.credentialKey, key) != 1 {
			return ErrCredentialMalformed
		}
		return nil
	}
	b.credentialKey = append([]byte(nil), key...)
	return nil
}

func (b *Broker) SetCredentialKeyIfUnset(key []byte) error {
	if b == nil || len(key) < 32 {
		return ErrCredentialMalformed
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.credentialKey) > 0 {
		return nil
	}
	b.credentialKey = append([]byte(nil), key...)
	return nil
}

func (b *Broker) ensureCredentialKeyLocked() error {
	if len(b.credentialKey) > 0 {
		return nil
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	b.credentialKey = raw
	return nil
}

// RegisterAgent keeps the explicit-secret API for protocol fixtures and
// migration tests. Production registration uses RegisterAgentWithCredential
// with an empty credential to receive a signed, restart-stable V8 token.
func (b *Broker) RegisterAgent(agentID, hostID, machineID, credential, nodeID string) error {
	_, err := b.RegisterAgentWithCredential(agentID, hostID, machineID, credential, nodeID)
	return err
}

// RegisterAgentWithCredential returns the credential that must be held by the
// Agent. An empty credential issues a short-lived signed capability; an
// explicit value remains a legacy opaque credential for compatibility fixtures.
func (b *Broker) RegisterAgentWithCredential(agentID, hostID, machineID, credential, nodeID string) (string, error) {
	if b == nil || agentID == "" || hostID == "" || machineID == "" {
		return "", ErrInvalidRegistration
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.registerAgentLocked(agentID, hostID, machineID, credential, nodeID)
}

// ConflictingDevice is control-plane metadata; only the authenticated Panel
// endpoint exposes it, so the Panel can verify that the old host was deleted.
func (b *Broker) ConflictingDevice(agentID, machineID string) (string, string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, item := range b.agents {
		if item.registration.MachineID == machineID && item.registration.AgentID != agentID && !item.registration.Revoked {
			return item.registration.AgentID, item.registration.HostID
		}
	}
	return "", ""
}

func (b *Broker) RebindDeletedDevice(agentID, hostID, machineID, previousAgentID, previousHostID string) (string, error) {
	if b == nil || agentID == "" || hostID == "" || machineID == "" || previousAgentID == "" || previousHostID == "" || agentID == previousAgentID {
		return "", ErrInvalidRegistration
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	old := b.agents[previousAgentID]
	if old == nil || old.registration.HostID != previousHostID || old.registration.MachineID != machineID {
		return "", ErrDuplicateIdentity
	}
	wasRevoked := old.registration.Revoked
	old.registration.Revoked = true
	credential, err := b.registerAgentLocked(agentID, hostID, machineID, "", "")
	if err != nil {
		old.registration.Revoked = wasRevoked
		return "", err
	}
	old.online = false
	for id, session := range b.sessions {
		if session.session.AgentID == previousAgentID {
			session.closeOnce.Do(func() { close(session.closed) })
			delete(b.sessions, id)
		}
	}
	return credential, nil
}

func (b *Broker) registerAgentLocked(agentID, hostID, machineID, credential, nodeID string) (string, error) {
	for _, item := range b.agents {
		if item.registration.MachineID == machineID && item.registration.AgentID != agentID && !item.registration.Revoked {
			return "", ErrDuplicateIdentity
		}
	}
	if nodeID == "" {
		nodeID = b.primaryNodeLocked()
	}
	state := b.agents[agentID]
	if state != nil && state.registration.HostID != hostID {
		return "", ErrDuplicateIdentity
	}
	if state != nil && state.registration.Revoked {
		return "", ErrRevoked
	}
	if state == nil {
		state = &agentState{}
		b.agents[agentID] = state
	}
	registration := Registration{AgentID: agentID, HostID: hostID, MachineID: machineID, NodeID: nodeID, Audience: "relay-agent", Scope: "tunnel:agent", Generation: state.generation, CredentialGeneration: state.credentialGeneration}
	signed := strings.TrimSpace(credential) == ""
	if signed {
		if err := b.ensureCredentialKeyLocked(); err != nil {
			return "", err
		}
		state.credentialGeneration++
		var err error
		state.credentialNonce, err = randomSecret()
		if err != nil {
			return "", err
		}
		registration.CredentialGeneration = state.credentialGeneration
		credential, err = issueRelayCredential(b.credentialKey, registration, b.now(), state.credentialGeneration, state.credentialNonce)
		if err != nil {
			return "", err
		}
	} else {
		state.credentialNonce = ""
	}
	state.registration = registration
	state.credentialHash = sha256.Sum256([]byte(credential))
	state.signedCredential = signed
	state.online = false
	return credential, nil
}

func (b *Broker) RotateAgentCredential(agentID, hostID string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	state, ok := b.agents[agentID]
	if !ok || state.registration.HostID != hostID || state.registration.Revoked {
		return "", ErrCredentialRejected
	}
	credential, err := randomSecret()
	if err != nil {
		return "", err
	}
	if state.signedCredential {
		if err := b.ensureCredentialKeyLocked(); err != nil {
			return "", err
		}
		state.credentialGeneration++
		state.credentialNonce, err = randomSecret()
		if err != nil {
			return "", err
		}
		state.registration.CredentialGeneration = state.credentialGeneration
		credential, err = issueRelayCredential(b.credentialKey, state.registration, b.now(), state.credentialGeneration, state.credentialNonce)
		if err != nil {
			return "", err
		}
	}
	state.credentialHash = sha256.Sum256([]byte(credential))
	return credential, nil
}

func (b *Broker) RevokeAgent(agentID, hostID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	state, ok := b.agents[agentID]
	if !ok || state.registration.HostID != hostID {
		return ErrCredentialRejected
	}
	state.registration.Revoked = true
	state.online = false
	for id, session := range b.sessions {
		if session.session.AgentID == agentID {
			session.closeOnce.Do(func() { close(session.closed) })
			delete(b.sessions, id)
		}
	}
	return nil
}

func (b *Broker) AuthenticateAgent(agentID, hostID, credential string) (Registration, error) {
	return b.AuthenticateAgentWithDevice(agentID, hostID, credential, "")
}

func (b *Broker) AuthenticateAgentWithDevice(agentID, hostID, credential, machineID string) (Registration, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.authenticateAgentLocked(agentID, hostID, credential, machineID)
}

func (b *Broker) authenticateAgentLocked(agentID, hostID, credential, machineID string) (Registration, error) {
	state, ok := b.agents[agentID]
	if ok && state.registration.Revoked {
		return Registration{}, ErrRevoked
	}
	if ok && state.registration.HostID != hostID {
		return Registration{}, ErrCredentialRejected
	}
	if ok && state.signedCredential {
		claims, err := verifyRelayCredential(b.credentialKey, credential, b.now(), machineID)
		if err != nil {
			return Registration{}, err
		}
		if machineID == "" || claims.AgentID != agentID || claims.HostID != hostID || claims.Generation != state.credentialGeneration || claims.Nonce != state.credentialNonce {
			return Registration{}, ErrCredentialRejected
		}
	} else if ok {
		hash := sha256.Sum256([]byte(credential))
		if subtle.ConstantTimeCompare(hash[:], state.credentialHash[:]) != 1 {
			return Registration{}, ErrCredentialRejected
		}
	} else {
		// A Relay restart discards only routing state. A valid signed
		// capability reconstructs the Relay-only identity without consulting
		// Panel business tables.
		claims, err := verifyRelayCredential(b.credentialKey, credential, b.now(), machineID)
		if err != nil {
			return Registration{}, err
		}
		if machineID == "" || claims.AgentID != agentID || claims.HostID != hostID {
			return Registration{}, ErrCredentialRejected
		}
		state = &agentState{
			registration:   Registration{AgentID: claims.AgentID, HostID: claims.HostID, MachineID: claims.MachineID, NodeID: claims.NodeID, Audience: claims.Audience, Scope: claims.Scope, CredentialGeneration: claims.Generation},
			credentialHash: sha256.Sum256([]byte(credential)), signedCredential: true,
			credentialGeneration: claims.Generation, credentialNonce: claims.Nonce,
		}
		b.agents[agentID] = state
	}
	state.registration.LastSeenAt = b.now().UTC()
	return state.registration, nil
}

func (b *Broker) AttachAgent(agentID, hostID, credential string) (uint64, error) {
	return b.AttachAgentWithDevice(agentID, hostID, credential, "")
}

func (b *Broker) AttachAgentWithDevice(agentID, hostID, credential, machineID string) (uint64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, err := b.authenticateAgentLocked(agentID, hostID, credential, machineID); err != nil {
		return 0, err
	}
	state := b.agents[agentID]
	state.generation++
	state.online = true
	state.registration.Generation = state.generation
	state.registration.LastSeenAt = b.now().UTC()
	return state.generation, nil
}

// DetachAgent is generation-aware. A delayed close from an old socket cannot
// take a newer connection offline.
func (b *Broker) DetachAgent(agentID string, generation uint64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	state, ok := b.agents[agentID]
	if !ok || state.generation != generation {
		return false
	}
	state.online = false
	for id, session := range b.sessions {
		if session.session.AgentID == agentID && session.session.ConnectionGeneration == generation {
			session.closeOnce.Do(func() { close(session.closed) })
			delete(b.sessions, id)
		}
	}
	return true
}

func (b *Broker) OpenSession(ctx context.Context, actor Actor, userID, hostID, agentID, channelType, target string, transport hostconnection.TransportKind) (Session, error) {
	return b.OpenSessionWithGenerationMode(ctx, actor, userID, hostID, agentID, channelType, target, "", transport, 0)
}

// OpenSessionWithGeneration preserves the Panel's purpose-session generation
// across the Relay hop. It lets the Agent ignore a delayed close from an older
// browser attempt even if a caller accidentally reuses a session identifier.
func (b *Broker) OpenSessionWithGeneration(ctx context.Context, actor Actor, userID, hostID, agentID, channelType, target string, transport hostconnection.TransportKind, generation uint64) (Session, error) {
	return b.OpenSessionWithGenerationMode(ctx, actor, userID, hostID, agentID, channelType, target, "", transport, generation)
}

// OpenSessionWithGenerationMode carries the already-authenticated desktop
// target mode across the Relay hop. LAN desktop sessions are allowed to use
// private addresses, but remain constrained to the fixed desktop port set;
// generic TCP and local sessions keep the default fail-closed policy.
func (b *Broker) OpenSessionWithGenerationMode(ctx context.Context, actor Actor, userID, hostID, agentID, channelType, target, targetMode string, transport hostconnection.TransportKind, generation uint64) (Session, error) {
	if err := ctx.Err(); err != nil {
		return Session{}, err
	}
	if actor != ActorPanel || userID == "" || hostID == "" || agentID == "" || channelType == "" {
		return Session{}, ErrSessionOwnership
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sweepLocked(b.now())
	agent, ok := b.agents[agentID]
	if !ok || agent.registration.HostID != hostID || agent.registration.Revoked || !agent.online {
		return Session{}, ErrRelayUnavailable
	}
	if b.countLocked(func(s Session) bool { return s.UserID == userID }) >= b.limits.PerUser || b.countLocked(func(s Session) bool { return s.HostID == hostID }) >= b.limits.PerHost || b.countLocked(func(s Session) bool { return s.AgentID == agentID }) >= b.limits.PerAgent || b.countLocked(func(s Session) bool { return s.RelayNodeID == agent.registration.NodeID }) >= b.limits.PerRelay {
		return Session{}, ErrSessionLimit
	}
	if target != "" {
		policy := b.policy
		if strings.Contains(strings.ToLower(targetMode), "lan") {
			// The Panel has already resolved and bounded this target. Reapply
			// the same private-address and fixed-port policy at the Relay so a
			// forged Panel frame cannot turn the Relay into an open proxy.
			policy.AllowPrivate = true
			if _, _, splitErr := net.SplitHostPort(target); splitErr != nil {
				return Session{}, splitErr
			}
			switch strings.ToLower(strings.TrimSpace(channelType)) {
			case "vnc", "desktop", "remote-desktop":
				policy.AllowedPorts = []remote.PortRange{{Min: 5900, Max: 5901}}
			case "rdp":
				policy.AllowedPorts = []remote.PortRange{{Min: 3389, Max: 3389}}
			case "tcp":
				// Port mappings created by an administrator may reach any
				// port of a private address in the host's own network.
			default:
				return Session{}, errors.New("LAN target is limited to desktop channels")
			}
		}
		if _, err := policy.ValidateTarget(ctx, target); err != nil {
			return Session{}, err
		}
	}
	now := b.now().UTC()
	sessionID, err := randomSecret()
	if err != nil {
		return Session{}, err
	}
	tunnelID, err := randomSecret()
	if err != nil {
		return Session{}, err
	}
	session := Session{SessionID: sessionID, TunnelID: tunnelID, Generation: generation, UserID: userID, HostID: hostID, AgentID: agentID, ChannelType: channelType, Target: target, Transport: transport, RelayNodeID: agent.registration.NodeID, ConnectionGeneration: agent.generation, State: hostconnection.LeaseConnecting, CreatedAt: now, LastActivityAt: now, LastHeartbeatAt: now, ExpiresAt: now.Add(b.limits.MaxLifetime)}
	queueSize := b.limits.QueueSize
	// A real VNC framebuffer can be several megabytes even when the Agent
	// chunks each read to 64 KiB. Keep the queue bounded, but give desktop
	// sessions enough slots for one complete burst so the first frame cannot
	// be mistaken for a slow-consumer failure. Interactive input remains P0
	// and is still serviced ahead of framebuffer data.
	if channelType == "vnc" || channelType == "rdp" {
		queueSize = desktopQueueSize
	}
	b.sessions[sessionID] = &sessionState{session: session, panelToAgent: NewWeightedPriorityQueue(queueSize), agentToPanel: NewWeightedPriorityQueue(queueSize), closed: make(chan struct{})}
	return session, nil
}

// CloseWithGeneration is the generation-aware form of Close. A zero
// generation preserves compatibility for non-desktop callers.
func (b *Broker) CloseWithGeneration(actor Actor, userID, sessionID string, generation uint64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	state, err := b.authorizeSessionLocked(actor, userID, sessionID)
	if err != nil {
		return err
	}
	if generation != 0 && state.session.Generation != generation {
		return ErrSessionOwnership
	}
	state.closeOnce.Do(func() { close(state.closed) })
	delete(b.sessions, sessionID)
	return nil
}

func (b *Broker) Transition(actor Actor, userID, sessionID string, next hostconnection.LeaseState) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	state, err := b.authorizeSessionLocked(actor, userID, sessionID)
	if err != nil {
		return err
	}
	if !validTransition(state.session.State, next) {
		return errors.New("invalid relay session state")
	}
	state.session.State = next
	state.session.LastActivityAt = b.now().UTC()
	return nil
}

// Heartbeat refreshes the session lease without transferring application
// bytes. It is actor- and ownership-checked just like data and state calls.
func (b *Broker) Heartbeat(actor Actor, userID, sessionID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	state, err := b.authorizeSessionLocked(actor, userID, sessionID)
	if err != nil {
		return err
	}
	now := b.now().UTC()
	state.session.LastActivityAt = now
	state.session.LastHeartbeatAt = now
	return nil
}

// HeartbeatAgent refreshes every session carried by one currently attached
// Agent generation. Transport-level ping/pong frames do not carry a session
// ID, so the server uses this method to keep otherwise idle sessions from
// expiring while the Agent socket is healthy.
func (b *Broker) HeartbeatAgent(agentID string, generation uint64) {
	if b == nil || agentID == "" || generation == 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now().UTC()
	for _, state := range b.sessions {
		if state.session.AgentID == agentID && state.session.ConnectionGeneration == generation {
			state.session.LastActivityAt = now
			state.session.LastHeartbeatAt = now
		}
	}
}

func (b *Broker) Send(actor Actor, userID, sessionID string, payload []byte) error {
	if len(payload) == 0 {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	state, err := b.authorizeSessionLocked(actor, userID, sessionID)
	if err != nil {
		return err
	}
	maxBytes := b.limits.MaxBytes
	if (state.session.ChannelType == "vnc" || state.session.ChannelType == "rdp") && maxBytes == 1<<30 {
		// 2K/4K desktop sessions sustain 3-6 MB/s and would otherwise exhaust the
		// 1 GiB default cap in minutes; still bounded by IdleTimeout/MaxLifetime.
		maxBytes = 64 << 30
	}
	if state.session.RXBytes+state.session.TXBytes+uint64(len(payload)) > maxBytes {
		return ErrFlowControl
	}
	channel := state.agentToPanel
	if actor == ActorPanel {
		channel = state.panelToAgent
	}
	// Queue admission and accounting happen under the broker lock. The send is
	// deliberately non-blocking, so a slow consumer cannot hold the lock or
	// grow memory without bound. Accounting is committed only after admission;
	// rejected frames must not make the session appear to have transferred data.
	if channel.Enqueue(framePriority(payload), payload) {
		now := b.now().UTC()
		state.session.LastActivityAt = now
		if actor == ActorPanel {
			state.session.TXBytes += uint64(len(payload))
		} else {
			state.session.RXBytes += uint64(len(payload))
		}
		return nil
	}
	select {
	case <-state.closed:
		return ErrSessionExpired
	default:
		return ErrFlowControl
	}
}

func (b *Broker) Receive(ctx context.Context, actor Actor, userID, sessionID string) ([]byte, error) {
	b.mu.Lock()
	state, err := b.authorizeSessionLocked(actor, userID, sessionID)
	if err != nil {
		b.mu.Unlock()
		return nil, err
	}
	channel := state.panelToAgent
	if actor == ActorPanel {
		channel = state.agentToPanel
	}
	closed := state.closed
	b.mu.Unlock()
	payload, receiveErr := channel.Receive(ctx, closed)
	if receiveErr != nil {
		return nil, receiveErr
	}
	{
		b.mu.Lock()
		current, ok := b.sessions[sessionID]
		if !ok || current != state {
			b.mu.Unlock()
			return nil, ErrSessionExpired
		}
		now := b.now().UTC()
		state.session.LastActivityAt = now
		b.mu.Unlock()
		return payload, nil
	}
}

func (b *Broker) Close(actor Actor, userID, sessionID string) error {
	return b.CloseWithGeneration(actor, userID, sessionID, 0)
}

func (b *Broker) Sessions() []Session {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sweepLocked(b.now())
	result := make([]Session, 0, len(b.sessions))
	for _, item := range b.sessions {
		result = append(result, item.session)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].SessionID < result[j].SessionID })
	return result
}

// QueueDepth reports the number of frames currently buffered across all
// sessions. It is used only for low-cardinality relay telemetry.
func (b *Broker) QueueDepth() uint64 {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	var total uint64
	for _, state := range b.sessions {
		total += uint64(state.panelToAgent.Len() + state.agentToPanel.Len())
	}
	return total
}

// DesktopQueueDepth reports only RDP/VNC frames. It intentionally keeps the
// metric aggregate so session IDs and host IDs never become metric labels.
func (b *Broker) DesktopQueueDepth() uint64 {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	var total uint64
	for _, state := range b.sessions {
		if !desktopChannel(state.session.ChannelType) {
			continue
		}
		total += uint64(state.panelToAgent.Len() + state.agentToPanel.Len())
	}
	return total
}

func (b *Broker) IsDesktopSession(sessionID string) bool {
	if b == nil || sessionID == "" {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	state, ok := b.sessions[sessionID]
	return ok && desktopChannel(state.session.ChannelType)
}

// SessionGeneration returns the purpose-session generation captured at open.
// A zero result means the caller is using a legacy/non-generation session.
func (b *Broker) SessionGeneration(sessionID string) uint64 {
	if b == nil || sessionID == "" {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if state, ok := b.sessions[sessionID]; ok {
		return state.session.Generation
	}
	return 0
}

func desktopChannel(channelType string) bool {
	switch strings.ToLower(strings.TrimSpace(channelType)) {
	case "vnc", "rdp", "desktop", "remote-desktop":
		return true
	default:
		return false
	}
}

func (b *Broker) Endpoint(attempt int) (Endpoint, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.endpoints) == 0 {
		return Endpoint{}, ErrRelayUnavailable
	}
	if attempt < 0 {
		attempt = 0
	}
	return b.endpoints[attempt%len(b.endpoints)], nil
}

func (b *Broker) authorizeSessionLocked(actor Actor, userID, sessionID string) (*sessionState, error) {
	state, ok := b.sessions[sessionID]
	if !ok {
		return nil, ErrSessionExpired
	}
	if actor != ActorPanel && actor != ActorAgent {
		return nil, ErrSessionOwnership
	}
	if actor == ActorPanel && (state.session.UserID != userID || userID == "") {
		return nil, ErrSessionOwnership
	}
	if actor == ActorAgent && (state.session.AgentID != userID || userID == "") {
		return nil, ErrSessionOwnership
	}
	if b.expiredLocked(state.session) {
		state.closeOnce.Do(func() { close(state.closed) })
		delete(b.sessions, sessionID)
		return nil, ErrSessionExpired
	}
	return state, nil
}

func (b *Broker) expiredLocked(session Session) bool {
	now := b.now()
	return !now.Before(session.ExpiresAt) || now.Sub(session.LastActivityAt) > b.limits.IdleTimeout
}
func (b *Broker) sweepLocked(now time.Time) {
	for id, state := range b.sessions {
		if !now.Before(state.session.ExpiresAt) || now.Sub(state.session.LastActivityAt) > b.limits.IdleTimeout {
			state.closeOnce.Do(func() { close(state.closed) })
			delete(b.sessions, id)
		}
	}
}
func (b *Broker) countLocked(predicate func(Session) bool) int {
	count := 0
	for _, item := range b.sessions {
		if predicate(item.session) {
			count++
		}
	}
	return count
}
func (b *Broker) primaryNodeLocked() string {
	if len(b.endpoints) > 0 {
		return b.endpoints[0].NodeID
	}
	return "relay-primary"
}

func randomSecret() (string, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func validTransition(from, to hostconnection.LeaseState) bool {
	if from == to {
		return true
	}
	switch from {
	case hostconnection.LeaseConnecting:
		return to == hostconnection.LeaseOnline || to == hostconnection.LeaseFallback || to == hostconnection.LeaseFailed || to == hostconnection.LeaseClosed
	case hostconnection.LeaseOnline:
		return to == hostconnection.LeaseDegraded || to == hostconnection.LeaseReconnecting || to == hostconnection.LeaseClosed || to == hostconnection.LeaseFailed
	case hostconnection.LeaseFallback:
		return to == hostconnection.LeaseOnline || to == hostconnection.LeaseReconnecting || to == hostconnection.LeaseFailed || to == hostconnection.LeaseClosed
	case hostconnection.LeaseReconnecting:
		return to == hostconnection.LeaseOnline || to == hostconnection.LeaseFallback || to == hostconnection.LeaseFailed || to == hostconnection.LeaseClosed
	case hostconnection.LeaseDegraded:
		return to == hostconnection.LeaseOnline || to == hostconnection.LeaseReconnecting || to == hostconnection.LeaseFailed || to == hostconnection.LeaseClosed
	}
	return false
}
