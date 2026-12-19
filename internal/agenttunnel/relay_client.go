package agenttunnel

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/gorilla/websocket"
)

// RelayClient is a Panel-side outbound client. One authenticated WebSocket is
// opened per purpose-bound session; this keeps ownership and cancellation
// local to the request while the Relay remains stateless at the Panel edge.
// A future connection pool can implement the same RelayConnector seam.
type RelayClientConfig struct {
	Endpoints  []string
	Credential string
	// TrustedCAPEM is an explicitly configured test/enterprise CA bundle.
	// TLS verification remains enabled; an empty value uses the system trust
	// store.
	TrustedCAPEM string
	TestMode     bool
	Dialer       *websocket.Dialer
}

type RelayClient struct {
	endpoints  []string
	credential string
	testMode   bool
	dialer     websocket.Dialer
	mu         sync.Mutex
	channels   map[string]*relayChannel
}

type relayChannel struct {
	session        agentsession.Session
	relaySessionID string
	ws             *websocket.Conn
	binary         bool
	incoming       chan protocol.TunnelFrame
	done           chan struct{}
	heartbeatStop  chan struct{}
	stopContext    func() bool
	once           sync.Once
	writeMu        sync.Mutex
}

const desktopRelayQueueSize = 256

func NewRelayClient(config RelayClientConfig) (*RelayClient, error) {
	if strings.TrimSpace(config.Credential) == "" {
		return nil, errors.New("relay credential is required")
	}
	if len(config.Endpoints) == 0 {
		return nil, errors.New("relay endpoint is required")
	}
	for _, endpoint := range config.Endpoints {
		if config.TestMode {
			if _, err := url.Parse(endpoint); err != nil {
				return nil, err
			}
		} else if _, err := remote.ValidateRelayEndpoint(endpoint); err != nil {
			return nil, err
		}
	}
	dialer := websocket.Dialer{HandshakeTimeout: 15 * time.Second, ReadBufferSize: 64 << 10, WriteBufferSize: 64 << 10}
	if config.Dialer != nil {
		dialer = *config.Dialer
	}
	if strings.TrimSpace(config.TrustedCAPEM) != "" && dialer.TLSClientConfig == nil {
		roots, err := x509.SystemCertPool()
		if err != nil || roots == nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM([]byte(config.TrustedCAPEM)) {
			return nil, errors.New("trusted relay CA bundle is invalid")
		}
		dialer.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}
	}
	return &RelayClient{endpoints: append([]string(nil), config.Endpoints...), credential: config.Credential, testMode: config.TestMode, dialer: dialer, channels: map[string]*relayChannel{}}, nil
}

func (r *RelayClient) Online(string) bool { return r != nil && len(r.endpoints) > 0 }

func (r *RelayClient) Open(ctx context.Context, session agentsession.Session) (*Channel, error) {
	if r == nil || len(r.endpoints) == 0 {
		return nil, ErrOffline
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var last error
	for _, endpoint := range r.endpoints {
		ws, binaryEnabled, err := r.dial(ctx, endpoint)
		if err != nil {
			last = err
			continue
		}
		queueSize := 32
		if session.Purpose == agentsession.RDP || session.Purpose == agentsession.VNC {
			// A real framebuffer is delivered as a burst of 64 KiB Agent
			// chunks. Keep the browser-side queue bounded while allowing one
			// complete desktop frame to cross Relay without truncation.
			queueSize = desktopRelayQueueSize
		}
		value := &relayChannel{session: session, ws: ws, binary: binaryEnabled, incoming: make(chan protocol.TunnelFrame, queueSize), done: make(chan struct{})}
		value.heartbeatStop = make(chan struct{})
		value.stopContext = context.AfterFunc(ctx, func() { _ = ws.Close() })
		requestID := session.RequestID
		if requestID == "" {
			requestID = session.ID
		}
		payload, _ := json.Marshal(struct {
			UserID      string `json:"userId"`
			HostID      string `json:"hostId"`
			AgentID     string `json:"agentId"`
			ChannelType string `json:"channelType"`
			Target      string `json:"target,omitempty"`
			Scheme      string `json:"scheme,omitempty"`
			Mode        string `json:"mode,omitempty"`
			Transport   string `json:"transport,omitempty"`
		}{UserID: session.UserID, HostID: session.HostID, AgentID: session.AgentID, ChannelType: session.ChannelType, Target: session.Target, Scheme: session.TargetScheme, Mode: session.TargetMode, Transport: "relay-wss"})
		_ = ws.SetWriteDeadline(time.Now().Add(15 * time.Second))
		if err = protocol.WriteTunnelWS(ws, protocol.TunnelFrame{Type: "open", RequestID: requestID, Generation: session.Generation, ChannelType: session.ChannelType, Purpose: string(session.Purpose), Payload: payload}, binaryEnabled); err != nil {
			if value.stopContext != nil {
				value.stopContext()
			}
			_ = ws.Close()
			last = err
			continue
		}
		_ = ws.SetReadDeadline(time.Now().Add(15 * time.Second))
		ack, err := protocol.ReadTunnelWS(ws)
		if err != nil || ack.Type == "error" || ack.SessionID == "" {
			if value.stopContext != nil {
				value.stopContext()
			}
			_ = ws.Close()
			if err == nil {
				err = errors.New(ack.Error)
			}
			last = err
			continue
		}
		value.relaySessionID = ack.SessionID
		ws.SetReadLimit(1 << 20)
		_ = ws.SetReadDeadline(time.Now().Add(90 * time.Second))
		ws.SetPongHandler(func(string) error {
			return ws.SetReadDeadline(time.Now().Add(90 * time.Second))
		})
		r.mu.Lock()
		r.channels[session.ID] = value
		r.mu.Unlock()
		go r.read(value)
		go r.heartbeat(value)
		return &Channel{relay: value}, nil
	}
	if last == nil {
		last = ErrOffline
	}
	return nil, last
}

func (r *RelayClient) dial(ctx context.Context, endpoint string) (*websocket.Conn, bool, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, false, err
	}
	if u.Scheme == "https" || u.Scheme == "http" {
		if u.Scheme == "https" {
			u.Scheme = "wss"
		} else {
			u.Scheme = "ws"
		}
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/relay/v8/panel/tunnel"
	u.RawQuery = ""
	header := http.Header{
		"Authorization":               []string{"Bearer " + r.credential},
		"X-V8-Actor":                  []string{"panel"},
		"X-V8-Audience":               []string{"relay-panel"},
		"X-V8-Scope":                  []string{"tunnel:panel"},
		protocol.TunnelEncodingHeader: []string{protocol.TunnelEncodingBinaryV1},
	}
	ws, response, err := r.dialer.DialContext(ctx, u.String(), header)
	binaryEnabled := response != nil && protocol.AcceptsBinaryTunnel(response.Header)
	if response != nil && response.Body != nil {
		_ = response.Body.Close()
	}
	return ws, binaryEnabled, err
}

func (r *RelayClient) read(value *relayChannel) {
	defer func() {
		value.close()
		r.mu.Lock()
		if current := r.channels[value.session.ID]; current == value {
			delete(r.channels, value.session.ID)
		}
		r.mu.Unlock()
	}()
	for {
		_ = value.ws.SetReadDeadline(time.Now().Add(90 * time.Second))
		frame, err := protocol.ReadTunnelWS(value.ws)
		if err != nil {
			return
		}
		if frame.Type == "pong" {
			continue
		}
		frame.SessionID = value.session.ID
		timer := time.NewTimer(30 * time.Second)
		select {
		case value.incoming <- frame:
			timer.Stop()
		case <-timer.C:
			return
		case <-value.done:
			timer.Stop()
			return
		}
	}
}

func (r *RelayClient) heartbeat(value *relayChannel) {
	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-value.heartbeatStop:
			return
		case <-value.done:
			return
		case <-ticker.C:
			if err := value.write(protocol.TunnelFrame{Type: "ping", SessionID: value.session.ID}); err != nil {
				value.close()
				return
			}
		}
	}
}

func (value *relayChannel) write(frame protocol.TunnelFrame) error {
	value.writeMu.Lock()
	defer value.writeMu.Unlock()
	select {
	case <-value.done:
		return ErrSession
	default:
	}
	frame.SessionID = value.relaySessionID
	_ = value.ws.SetWriteDeadline(time.Now().Add(15 * time.Second))
	return protocol.WriteTunnelWS(value.ws, frame, value.binary)
}
func (value *relayChannel) close() {
	value.once.Do(func() {
		close(value.done)
		if value.heartbeatStop != nil {
			close(value.heartbeatStop)
		}
		if value.stopContext != nil {
			value.stopContext()
		}
		_ = value.ws.Close()
	})
}

func (r *RelayClient) Close(sessionID string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	value := r.channels[sessionID]
	delete(r.channels, sessionID)
	r.mu.Unlock()
	if value != nil {
		_ = value.write(protocol.TunnelFrame{Type: "close", SessionID: sessionID, Generation: value.session.Generation})
		value.close()
	}
}

func (r *RelayClient) ObservedHost(userID, hostID, agentID string) (bool, int) {
	if r == nil {
		return false, 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 0
	for _, value := range r.channels {
		if value.session.UserID != userID || value.session.HostID != hostID || value.session.AgentID != agentID {
			continue
		}
		select {
		case <-value.done:
			continue
		default:
			count++
		}
	}
	return count > 0, count
}
