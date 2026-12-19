// Package agenttunnel owns authenticated outbound WebSocket connections from Agents.
package agenttunnel

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/gorilla/websocket"
)

var (
	ErrOffline = errors.New("agent tunnel is unavailable")
	ErrFrame   = errors.New("agent tunnel frame is invalid")
	ErrSession = errors.New("agent tunnel session is unavailable")
)

// dispatchBackpressureTimeout bounds how long a peer can stop consuming a
// session queue. Once exceeded the peer is closed, which unblocks the HTTP
// read loop and lets the normal disconnect cleanup release every channel.
const (
	dispatchBackpressureTimeout        = 2 * time.Second
	desktopDispatchBackpressureTimeout = 12 * time.Second
)

type agentAuthenticator interface {
	Authenticate(context.Context, string, string, string) (agent.Record, error)
}
type sessionCloser interface{ CloseAgent(string) }

// RelayConnector is the production fallback used when an Agent is not
// directly connected to Panel. Implementations own their outbound Relay
// connection and return the same purpose-bound Channel abstraction.
type RelayConnector interface {
	Open(context.Context, agentsession.Session) (*Channel, error)
	Close(string)
	Online(string) bool
}

// Manager keeps one outbound connection per authenticated Agent identity.
// Any replacement atomically closes the old peer before accepting traffic.
type Manager struct {
	agents     agentAuthenticator
	sessions   sessionCloser
	mu         sync.RWMutex
	peers      map[string]*peer
	channels   map[string]*channel
	disconnect func(string)
	state      func(string, string, bool)
	relay      RelayConnector
	upgrader   websocket.Upgrader
}

func (m *Manager) SetDisconnectHandler(handler func(string)) {
	m.mu.Lock()
	m.disconnect = handler
	m.mu.Unlock()
}

// SetStateHandler reports authenticated peer replacement and disconnects with
// the Agent and Host identity. It is deliberately separate from the legacy
// interruption callback so connection state can be observed without changing
// task cancellation semantics.
func (m *Manager) SetStateHandler(handler func(agentID, hostID string, online bool)) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.state = handler
	m.mu.Unlock()
}

func (m *Manager) SetRelayConnector(connector RelayConnector) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.relay = connector
	m.mu.Unlock()
}

type peer struct {
	agentID  string
	hostID   string
	ws       *websocket.Conn
	binary   bool
	writeMu  sync.Mutex
	done     chan struct{}
	doneOnce sync.Once
}
type channel struct {
	session  agentsession.Session
	incoming chan protocol.TunnelFrame
	done     chan struct{}
}

// Channel is a purpose-bound Panel-to-Agent conversation. It cannot select a
// target host or Agent beyond the session that created it.
type Channel struct {
	manager *Manager
	value   *channel
	relay   *relayChannel
	// flow is set once the Agent offered to wait for acknowledgements of
	// shell output (T-01); every output frame taken is then acknowledged.
	flow atomic.Bool
}

func (c *Channel) IsRelay() bool { return c != nil && c.relay != nil }

// SessionID works for both direct and Relay channels; code that reached into
// value.session crashed the panel when an Agent was connected via the Relay.
func (c *Channel) SessionID() string {
	switch {
	case c == nil:
		return ""
	case c.relay != nil:
		return c.relay.session.ID
	case c.value != nil:
		return c.value.session.ID
	}
	return ""
}

func New(agents agentAuthenticator, sessions sessionCloser) *Manager {
	return &Manager{agents: agents, sessions: sessions, peers: map[string]*peer{}, channels: map[string]*channel{}, upgrader: websocket.Upgrader{ReadBufferSize: 64 << 10, WriteBufferSize: 64 << 10, CheckOrigin: agentOrigin}}
}

func agentOrigin(request *http.Request) bool {
	// Agents are non-browser clients. A browser Origin is never valid here.
	return request.Header.Get("Origin") == ""
}

func (m *Manager) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet || m == nil || m.agents == nil {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	agentID, hostID := request.URL.Query().Get("agentId"), request.URL.Query().Get("hostId")
	credential := agentCredential(request)
	record, err := m.agents.Authenticate(request.Context(), agentID, credential, hostID)
	if err != nil || record.AgentID != agentID || record.HostID != hostID {
		http.Error(writer, "agent credential rejected", http.StatusUnauthorized)
		return
	}
	respHeader, binaryEnabled := protocol.TunnelBinaryResponseHeader(request.Header)
	ws, err := m.upgrader.Upgrade(writer, request, respHeader)
	if err != nil {
		return
	}
	peer := &peer{agentID: agentID, hostID: hostID, ws: ws, binary: binaryEnabled, done: make(chan struct{})}
	m.replace(peer)
	defer m.remove(peer)
	defer ws.Close()
	ws.SetReadLimit(1 << 20)
	_ = ws.SetReadDeadline(time.Now().Add(90 * time.Second))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(90 * time.Second)) })
	for {
		frame, err := protocol.ReadTunnelWS(ws)
		if err != nil {
			return
		}
		_ = ws.SetReadDeadline(time.Now().Add(90 * time.Second))
		if !validInbound(frame) {
			_ = peer.write(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "invalid tunnel frame"})
			continue
		}
		if frame.Type == "ping" {
			_ = peer.write(protocol.TunnelFrame{Type: "pong"})
			continue
		}
		if !m.dispatch(peer.agentID, frame) {
			_ = peer.write(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "no active panel session"})
		}
	}
}

func validInbound(frame protocol.TunnelFrame) bool {
	if frame.Type == "ping" {
		return frame.SessionID == "" && len(frame.Payload) == 0
	}
	return frame.SessionID != "" && frame.Type != "" && len(frame.Payload) <= 1<<20 && len(frame.Binary) <= 1<<20
}

func (m *Manager) replace(next *peer) {
	m.mu.Lock()
	previous := m.peers[next.agentID]
	if previous != nil {
		m.closeAgentChannelsLocked(next.agentID)
	}
	m.peers[next.agentID] = next
	handler := m.disconnect
	state := m.state
	m.mu.Unlock()
	if previous != nil {
		previous.close()
		if m.sessions != nil {
			m.sessions.CloseAgent(next.agentID)
		}
		if handler != nil {
			handler(next.agentID)
		}
		if state != nil {
			state(previous.agentID, previous.hostID, false)
		}
	}
	if state != nil {
		state(next.agentID, next.hostID, true)
	}
}
func (m *Manager) remove(value *peer) {
	if value == nil {
		return
	}
	m.mu.Lock()
	current := m.peers[value.agentID] == value
	if current {
		delete(m.peers, value.agentID)
		m.closeAgentChannelsLocked(value.agentID)
	}
	handler := m.disconnect
	state := m.state
	m.mu.Unlock()
	if current && m.sessions != nil {
		m.sessions.CloseAgent(value.agentID)
	}
	if current && handler != nil {
		handler(value.agentID)
	}
	if current && state != nil {
		state(value.agentID, value.hostID, false)
	}
	value.close()
}
func (m *Manager) closeAgentChannels(agentID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closeAgentChannelsLocked(agentID)
}
func (m *Manager) closeAgentChannelsLocked(agentID string) {
	for id, item := range m.channels {
		if item.session.AgentID == agentID {
			delete(m.channels, id)
			close(item.done)
		}
	}
}
func (m *Manager) Online(agentID string) bool {
	m.mu.RLock()
	_, ok := m.peers[agentID]
	relay := m.relay
	m.mu.RUnlock()
	return ok || relay != nil && relay.Online(agentID)
}
func (p *peer) close() {
	if p == nil {
		return
	}
	p.doneOnce.Do(func() {
		close(p.done)
		_ = p.ws.Close()
	})
}
func (p *peer) write(frame protocol.TunnelFrame) error {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	_ = p.ws.SetWriteDeadline(time.Now().Add(15 * time.Second))
	err := protocol.WriteTunnelWS(p.ws, frame, p.binary)
	if err != nil {
		// After a failed write the WebSocket is unusable; drop it now so the
		// Agent reconnects instead of the host looking online for 90 seconds.
		p.close()
	}
	return err
}
func (m *Manager) dispatch(agentID string, frame protocol.TunnelFrame) bool {
	m.mu.RLock()
	peer, peerOK := m.peers[agentID]
	item, ok := m.channels[frame.SessionID]
	m.mu.RUnlock()
	if !peerOK || peer == nil || !ok || item.session.AgentID != agentID {
		return false
	}
	select {
	case <-peer.done:
		return false
	case <-item.done:
		return false
	default:
	}
	timeout := dispatchBackpressureTimeout
	if item.session.Purpose == agentsession.RDP || item.session.Purpose == agentsession.VNC {
		timeout = desktopDispatchBackpressureTimeout
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case item.incoming <- frame:
		return true
	case <-peer.done:
		return false
	case <-item.done:
		return false
	case <-timer.C:
		// Only this conversation is too slow; the Agent's other sessions keep
		// going. Close writes to the peer, so it must not hold up the read loop.
		go m.Close(frame.SessionID)
		return false
	}
}

// Open binds a pre-authorized Agent session to the currently connected Agent.
func (m *Manager) Open(session agentsession.Session) (*Channel, error) {
	return m.OpenContext(context.Background(), session)
}

func (m *Manager) OpenContext(ctx context.Context, session agentsession.Session) (*Channel, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	peer := m.peers[session.AgentID]
	relay := m.relay
	if peer == nil {
		m.mu.Unlock()
		if relay != nil {
			return relay.Open(ctx, session)
		}
		return nil, ErrOffline
	}
	if _, exists := m.channels[session.ID]; exists {
		m.mu.Unlock()
		return nil, ErrSession
	}
	queueSize := 32
	if session.Purpose == agentsession.RDP || session.Purpose == agentsession.VNC {
		queueSize = desktopRelayQueueSize
	}
	item := &channel{session: session, incoming: make(chan protocol.TunnelFrame, queueSize), done: make(chan struct{})}
	m.channels[session.ID] = item
	m.mu.Unlock()
	requestID := session.RequestID
	if requestID == "" {
		requestID = session.ID
	}
	channelType := session.ChannelType
	if channelType == "" {
		channelType = string(session.Purpose)
	}
	openFrame := protocol.TunnelFrame{Type: "open", SessionID: session.ID, RequestID: requestID, Generation: session.Generation, ChannelType: channelType, Purpose: string(session.Purpose)}
	if session.Target != "" {
		openFrame.Payload = MarshalPayload(struct {
			Target string `json:"target"`
			Scheme string `json:"scheme,omitempty"`
			Mode   string `json:"mode,omitempty"`
		}{Target: session.Target, Scheme: session.TargetScheme, Mode: session.TargetMode})
	}
	if err := peer.write(openFrame); err != nil {
		m.Close(session.ID)
		if relay != nil {
			if fallback, fallbackErr := relay.Open(ctx, session); fallbackErr == nil {
				return fallback, nil
			} else {
				return nil, errors.Join(err, fallbackErr)
			}
		}
		return nil, err
	}
	return &Channel{manager: m, value: item}, nil
}
func (c *Channel) Receive(ctx context.Context) (protocol.TunnelFrame, error) {
	if c == nil || c.value == nil && c.relay == nil {
		return protocol.TunnelFrame{}, ErrSession
	}
	var frame protocol.TunnelFrame
	var err error
	if c.relay != nil {
		frame, err = receiveQueued(ctx, c.relay.incoming, c.relay.done)
	} else {
		frame, err = receiveQueued(ctx, c.value.incoming, c.value.done)
	}
	if err == nil {
		c.acknowledge(frame)
	}
	return frame, err
}

// acknowledge tells an Agent that offered flow control how much shell output
// the panel has taken, so it sends more. An Agent that did not offer it is
// never sent an acknowledgement (older Agents answer it with an error).
func (c *Channel) acknowledge(frame protocol.TunnelFrame) {
	switch {
	case frame.Type == "opened" && offersFlow(frame.Payload):
		c.flow.Store(true)
		_ = c.Send(protocol.TunnelFrame{Type: "ack", SessionID: frame.SessionID})
	case frame.Type == "data" && frame.Sequence > 0 && c.flow.Load():
		_ = c.Send(protocol.TunnelFrame{Type: "ack", SessionID: frame.SessionID, Sequence: frame.Sequence})
	}
}

func offersFlow(payload json.RawMessage) bool {
	var offer struct {
		Flow int `json:"flow"`
	}
	return len(payload) > 0 && json.Unmarshal(payload, &offer) == nil && offer.Flow > 0
}

// A transport can close immediately after its final response was dispatched.
// Drain those authenticated frames in order before reporting disconnection.
// This does not resend requests or retry a possibly completed mutation.
func receiveQueued(ctx context.Context, incoming <-chan protocol.TunnelFrame, done <-chan struct{}) (protocol.TunnelFrame, error) {
	if err := ctx.Err(); err != nil {
		return protocol.TunnelFrame{}, err
	}
	select {
	case frame, ok := <-incoming:
		if !ok {
			return protocol.TunnelFrame{}, ErrSession
		}
		return frame, nil
	default:
	}
	select {
	case <-ctx.Done():
		return protocol.TunnelFrame{}, ctx.Err()
	case frame, ok := <-incoming:
		if !ok {
			return protocol.TunnelFrame{}, ErrSession
		}
		return frame, nil
	case <-done:
		select {
		case frame, ok := <-incoming:
			if ok {
				return frame, nil
			}
		default:
		}
		return protocol.TunnelFrame{}, ErrSession
	}
}

func (c *Channel) Send(frame protocol.TunnelFrame) error {
	if c == nil || c.value == nil && c.relay == nil {
		return ErrSession
	}
	if c.relay != nil {
		if frame.SessionID != c.relay.session.ID {
			return ErrSession
		}
		if frame.Generation == 0 {
			frame.Generation = c.relay.session.Generation
		}
		if frame.RequestID == "" {
			frame.RequestID = c.relay.session.RequestID
		}
		if frame.ChannelType == "" {
			frame.ChannelType = c.relay.session.ChannelType
		}
		noted := ledger(c.relay.session, &frame)
		if err := c.relay.write(frame); err != nil {
			return err
		}
		noted()
		return nil
	}
	if frame.SessionID != c.value.session.ID {
		return ErrSession
	}
	if frame.Generation == 0 {
		frame.Generation = c.value.session.Generation
	}
	c.manager.mu.RLock()
	peer := c.manager.peers[c.value.session.AgentID]
	c.manager.mu.RUnlock()
	if peer == nil {
		return ErrOffline
	}
	if frame.RequestID == "" {
		frame.RequestID = c.value.session.RequestID
	}
	if frame.ChannelType == "" {
		frame.ChannelType = c.value.session.ChannelType
	}
	noted := ledger(c.value.session, &frame)
	if err := peer.write(frame); err != nil {
		return err
	}
	noted()
	return nil
}
func (m *Manager) Close(sessionID string) {
	m.mu.Lock()
	item := m.channels[sessionID]
	if item != nil {
		delete(m.channels, sessionID)
		close(item.done)
	}
	var peer *peer
	if item != nil {
		peer = m.peers[item.session.AgentID]
	}
	m.mu.Unlock()
	if item != nil && peer != nil {
		_ = peer.write(protocol.TunnelFrame{Type: "close", SessionID: sessionID, Generation: item.session.Generation})
	}
	if m != nil {
		m.mu.RLock()
		relay := m.relay
		m.mu.RUnlock()
		if relay != nil {
			relay.Close(sessionID)
		}
	}
}
func agentCredential(request *http.Request) string {
	const prefix = "Agent "
	value := request.Header.Get("Authorization")
	if len(value) < len(prefix) || value[:len(prefix)] != prefix {
		return ""
	}
	return value[len(prefix):]
}

// MarshalPayload keeps callers from constructing subtly invalid raw payloads.
func MarshalPayload(value any) json.RawMessage { raw, _ := json.Marshal(value); return raw }

// ObservedHost reports only this actor's live channels for an already authorized
// host. Configured relay endpoints are deliberately not proof of authentication.
func (m *Manager) ObservedHost(userID, hostID, agentID string) (authenticated bool, sessions int, relayConfigured bool) {
	if m == nil {
		return
	}
	m.mu.RLock()
	peer := m.peers[agentID]
	authenticated = peer != nil && peer.hostID == hostID
	relay := m.relay
	relayConfigured = relay != nil
	for _, value := range m.channels {
		if value.session.UserID == userID && value.session.HostID == hostID && value.session.AgentID == agentID {
			sessions++
		}
	}
	m.mu.RUnlock()
	if reader, ok := relay.(interface {
		ObservedHost(string, string, string) (bool, int)
	}); ok {
		observed, count := reader.ObservedHost(userID, hostID, agentID)
		authenticated = authenticated || observed
		sessions += count
	}
	return
}
