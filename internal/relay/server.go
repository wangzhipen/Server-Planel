package relay

// server.go contains the network boundary for the V8 Relay. Broker remains
// transport neutral; this layer is responsible for TLS terminated by the
// process, actor separation, framing, bounded pumps and health telemetry.

import (
	"bufio"
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/hostconnection"
	"github.com/gorilla/websocket"
)

const (
	agentTunnelPath = "/relay/v8/agent/tunnel"
	panelTunnelPath = "/relay/v8/panel/tunnel"
	agentStreamPath = "/relay/v8/agent/stream"
)

type ServerConfig struct {
	Broker          *Broker
	PanelCredential string
	NodeID          string
	ReadLimit       int64
	WriteTimeout    time.Duration
	IdleHeartbeat   time.Duration
}

type relayMetrics struct {
	authFailures, credentialRefresh, credentialExpired, credentialClockSkew,
	connectFailures, fallbackTotal, slowConsumers atomic.Uint64
	rxBytes, txBytes, activeAgents, activePanels, activeSessions, queueDepth atomic.Uint64
	desktopSessions, desktopBytesRX, desktopBytesTX, desktopQueueDepth,
	desktopFirstByteMicros, desktopSessionErrors atomic.Uint64
}

// Server is safe to mount below an existing HTTPS server. The standalone
// command in cmd/relay refuses to start without a certificate and key.
type Server struct {
	broker                  *Broker
	panelCredential         string
	nodeID                  string
	readLimit               int64
	writeTimeout, heartbeat time.Duration
	upgrader                websocket.Upgrader
	metrics                 relayMetrics
}

func NewServer(config ServerConfig) (*Server, error) {
	if config.Broker == nil {
		return nil, errors.New("relay broker is required")
	}
	if strings.TrimSpace(config.PanelCredential) == "" {
		return nil, errors.New("relay panel credential is required")
	}
	if config.ReadLimit <= 0 {
		config.ReadLimit = 1 << 20
	}
	if config.WriteTimeout <= 0 {
		config.WriteTimeout = 15 * time.Second
	}
	if config.IdleHeartbeat <= 0 {
		config.IdleHeartbeat = 25 * time.Second
	}
	if config.NodeID == "" {
		config.NodeID = "relay-primary"
	}
	if err := config.Broker.SetCredentialKeyIfUnset(DeriveCredentialKey(config.PanelCredential)); err != nil {
		return nil, err
	}
	return &Server{
		broker: config.Broker, panelCredential: config.PanelCredential, nodeID: config.NodeID,
		readLimit: config.ReadLimit, writeTimeout: config.WriteTimeout, heartbeat: config.IdleHeartbeat,
		upgrader: websocket.Upgrader{ReadBufferSize: 64 << 10, WriteBufferSize: 64 << 10, CheckOrigin: func(r *http.Request) bool { return r.Header.Get("Origin") == "" }},
	}, nil
}

// ValidateTLSConfig is intentionally explicit. A production Relay cannot be
// started with a missing certificate, an HTTP endpoint or InsecureSkipVerify.
func ValidateTLSConfig(certFile, keyFile string, testMode bool) error {
	if testMode {
		return nil
	}
	if strings.TrimSpace(certFile) == "" || strings.TrimSpace(keyFile) == "" {
		return errors.New("relay TLS certificate and key are required")
	}
	if _, err := tls.LoadX509KeyPair(certFile, keyFile); err != nil {
		return fmt.Errorf("load relay TLS certificate: %w", err)
	}
	return nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s == nil || s.broker == nil {
		http.Error(w, "relay unavailable", http.StatusServiceUnavailable)
		return
	}
	switch r.URL.Path {
	case "/health":
		s.health(w, r)
	case "/ready":
		s.ready(w, r)
	case "/metrics":
		s.metricsHandler(w, r)
	case agentTunnelPath:
		s.agentWebSocket(w, r)
	case panelTunnelPath:
		s.panelWebSocket(w, r)
	case agentStreamPath:
		s.agentStream(w, r)
	case "/relay/v8/agent/register":
		s.registerAgent(w, r)
	default:
		http.NotFound(w, r)
	}
}

type registerRequest struct {
	AgentID         string `json:"agentId"`
	HostID          string `json:"hostId"`
	MachineID       string `json:"machineId"`
	Credential      string `json:"credential,omitempty"`
	NodeID          string `json:"nodeId,omitempty"`
	PreviousAgentID string `json:"previousAgentId,omitempty"`
	PreviousHostID  string `json:"previousHostId,omitempty"`
}

// registerAgent is Panel-to-Relay control traffic. It is separate from the
// Agent data socket and returns a Panel-rooted, Relay-only credential to the
// authenticated Panel caller. Re-registration is the explicit refresh path.
func (s *Server) registerAgent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || s.authenticatePanel(r) != nil {
		s.metrics.authFailures.Add(1)
		http.Error(w, "panel credential rejected", http.StatusUnauthorized)
		return
	}
	var request registerRequest
	if json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&request) != nil || request.AgentID == "" || request.HostID == "" || request.MachineID == "" {
		http.Error(w, "invalid registration", http.StatusBadRequest)
		return
	}
	var credential string
	var err error
	if request.PreviousAgentID != "" || request.PreviousHostID != "" {
		credential, err = s.broker.RebindDeletedDevice(request.AgentID, request.HostID, request.MachineID, request.PreviousAgentID, request.PreviousHostID)
	} else {
		credential, err = s.broker.RegisterAgentWithCredential(request.AgentID, request.HostID, request.MachineID, request.Credential, request.NodeID)
	}
	if err != nil {
		if errors.Is(err, ErrDuplicateIdentity) {
			agentID, hostID := s.broker.ConflictingDevice(request.AgentID, request.MachineID)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "DUPLICATE_DEVICE_IDENTITY", "previousAgentId": agentID, "previousHostId": hostID})
			return
		}
		status := http.StatusConflict
		if errors.Is(err, ErrCredentialRejected) || errors.Is(err, ErrRevoked) {
			status = http.StatusForbidden
		}
		http.Error(w, err.Error(), status)
		return
	}
	if strings.TrimSpace(request.Credential) == "" {
		s.metrics.credentialRefresh.Add(1)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "relayCredential": credential, "nodeId": s.nodeID})
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	// Do not expose node IDs, identity counts or credentials on liveness.
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}
func (s *Server) ready(w http.ResponseWriter, _ *http.Request) {
	if s.panelCredential == "" || s.broker == nil {
		http.Error(w, `{"status":"not_ready"}`, http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "ready"})
}

// metricsAllowed admits a local scraper (a loopback peer that no proxy
// relayed) or a caller presenting the panel credential: the Relay listens
// on a public port and its counters are not for everyone.
func (s *Server) metricsAllowed(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	relayed := r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Real-Ip") != "" || r.Header.Get("Forwarded") != ""
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() && !relayed {
		return true
	}
	presented := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	return presented != "" && subtle.ConstantTimeCompare([]byte(presented), []byte(s.panelCredential)) == 1
}

func (s *Server) metricsHandler(w http.ResponseWriter, r *http.Request) {
	if !s.metricsAllowed(r) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="server-panel-relay-metrics"`)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	// Teardown is asynchronous; refresh gauges at scrape time as well as on
	// send/close paths so a scrape can never expose a stale backlog sample.
	s.refreshQueueMetrics()
	m := &s.metrics
	f := func(name string, value uint64) { _, _ = fmt.Fprintf(w, "v8_relay_%s %d\n", name, value) }
	f("auth_failures_total", m.authFailures.Load())
	f("credential_refresh_total", m.credentialRefresh.Load())
	f("credential_expired_total", m.credentialExpired.Load())
	f("credential_clock_skew_total", m.credentialClockSkew.Load())
	f("connect_failures_total", m.connectFailures.Load())
	f("fallback_total", m.fallbackTotal.Load())
	f("slow_consumer_total", m.slowConsumers.Load())
	f("rx_bytes_total", m.rxBytes.Load())
	f("tx_bytes_total", m.txBytes.Load())
	f("active_agents", m.activeAgents.Load())
	f("active_panels", m.activePanels.Load())
	f("active_sessions", m.activeSessions.Load())
	f("queue_depth", m.queueDepth.Load())
	f("desktop_sessions_active", m.desktopSessions.Load())
	f("desktop_bytes_rx_total", m.desktopBytesRX.Load())
	f("desktop_bytes_tx_total", m.desktopBytesTX.Load())
	f("desktop_queue_depth", m.desktopQueueDepth.Load())
	if micros := m.desktopFirstByteMicros.Load(); micros > 0 {
		_, _ = fmt.Fprintf(w, "v8_relay_desktop_first_byte_seconds %.6f\n", float64(micros)/1_000_000)
	} else {
		_, _ = fmt.Fprintln(w, "v8_relay_desktop_first_byte_seconds 0")
	}
	f("desktop_session_errors_total", m.desktopSessionErrors.Load())
}

// refreshQueueMetrics keeps aggregate gauges accurate after an asynchronous
// session/connection teardown. A send updates the gauges on its fast path, but
// cleanup can happen without another frame; leaving the last value visible
// would make an empty Relay look backlogged to operators and autoscalers.
func (s *Server) refreshQueueMetrics() {
	if s == nil || s.broker == nil {
		return
	}
	s.metrics.queueDepth.Store(s.broker.QueueDepth())
	s.metrics.desktopQueueDepth.Store(s.broker.DesktopQueueDepth())
}

func (s *Server) authenticateAgent(r *http.Request) (string, string, error) {
	if r.Header.Get("X-V8-Actor") != "agent" || r.Header.Get("X-V8-Audience") != "relay-agent" || r.Header.Get("X-V8-Scope") != "tunnel:agent" {
		return "", "", ErrCredentialRejected
	}
	agentID, hostID := strings.TrimSpace(r.URL.Query().Get("agentId")), strings.TrimSpace(r.URL.Query().Get("hostId"))
	const prefix = "Agent "
	auth := r.Header.Get("Authorization")
	if agentID == "" || hostID == "" || !strings.HasPrefix(auth, prefix) || len(auth) == len(prefix) {
		return "", "", ErrCredentialRejected
	}
	machineID := strings.TrimSpace(r.Header.Get("X-V8-Device-ID"))
	if _, err := s.broker.AuthenticateAgentWithDevice(agentID, hostID, strings.TrimPrefix(auth, prefix), machineID); err != nil {
		return "", "", err
	}
	return agentID, hostID, nil
}

func (s *Server) recordAgentCredentialError(err error) {
	if errors.Is(err, ErrCredentialExpired) {
		s.metrics.credentialExpired.Add(1)
		return
	}
	if errors.Is(err, ErrCredentialClockSkew) {
		s.metrics.credentialClockSkew.Add(1)
		return
	}
	s.metrics.authFailures.Add(1)
}

func (s *Server) rejectAgentCredential(writer http.ResponseWriter, err error) {
	s.recordAgentCredentialError(err)
	message := "agent credential rejected"
	switch {
	case errors.Is(err, ErrCredentialExpired):
		message = "RELAY_CREDENTIAL_EXPIRED"
	case errors.Is(err, ErrCredentialClockSkew):
		message = "CLOCK_SKEW"
	}
	http.Error(writer, message, http.StatusUnauthorized)
}
func (s *Server) authenticatePanel(r *http.Request) error {
	if r.Header.Get("X-V8-Actor") != "panel" || r.Header.Get("X-V8-Audience") != "relay-panel" || r.Header.Get("X-V8-Scope") != "tunnel:panel" {
		return ErrCredentialRejected
	}
	const prefix = "Bearer "
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, prefix) || len(auth) == len(prefix) {
		return ErrCredentialRejected
	}
	if subtle.ConstantTimeCompare([]byte(strings.TrimPrefix(auth, prefix)), []byte(s.panelCredential)) != 1 {
		return ErrCredentialRejected
	}
	return nil
}

func (s *Server) agentWebSocket(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	agentID, _, err := s.authenticateAgent(r)
	if err != nil {
		s.rejectAgentCredential(w, err)
		return
	}
	generation, err := s.broker.AttachAgentWithDevice(agentID, r.URL.Query().Get("hostId"), strings.TrimPrefix(r.Header.Get("Authorization"), "Agent "), strings.TrimSpace(r.Header.Get("X-V8-Device-ID")))
	if err != nil {
		s.rejectAgentCredential(w, err)
		return
	}
	respHeader, binaryEnabled := protocol.TunnelBinaryResponseHeader(r.Header)
	ws, err := s.upgrader.Upgrade(w, r, respHeader)
	if err != nil {
		s.metrics.connectFailures.Add(1)
		return
	}
	s.metrics.activeAgents.Add(1)
	defer s.metrics.activeAgents.Add(^uint64(0))
	defer ws.Close()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	var writeMu sync.Mutex
	write := func(frame protocol.TunnelFrame) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = ws.SetWriteDeadline(time.Now().Add(s.writeTimeout))
		err := protocol.WriteTunnelWS(ws, frame, binaryEnabled)
		if err == nil {
			s.metrics.txBytes.Add(uint64(len(frame.Payload) + len(frame.Binary)))
		}
		return err
	}
	go s.pumpAgent(ctx, agentID, write)
	ws.SetReadLimit(s.readLimit)
	_ = ws.SetReadDeadline(time.Now().Add(90 * time.Second))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(90 * time.Second)) })
	// Every connect and disconnect is logged with why and for how long, so
	// a host that keeps dropping can be diagnosed from the relay log.
	connected := time.Now()
	hostID := r.URL.Query().Get("hostId")
	disconnect := "agent closed the connection"
	sessionErrors := 0
	log.Printf("relay agent %s (host %s) connected from %s", agentID, hostID, r.RemoteAddr)
	defer func() {
		replaced := !s.broker.DetachAgent(agentID, generation)
		if replaced {
			disconnect += "; a newer connection had already replaced it"
		}
		log.Printf("relay agent %s (host %s) disconnected after %s: %s", agentID, hostID, time.Since(connected).Round(time.Second), disconnect)
		s.refreshQueueMetrics()
	}()
	for {
		frame, err := protocol.ReadTunnelWS(ws)
		if err != nil {
			disconnect = readFailure(err)
			return
		}
		_ = ws.SetReadDeadline(time.Now().Add(90 * time.Second))
		if frame.Type == "ping" {
			s.broker.HeartbeatAgent(agentID, generation)
			if write(protocol.TunnelFrame{Type: "pong"}) != nil {
				disconnect = "could not answer a heartbeat"
				return
			}
			continue
		}
		if !validRelayFrame(frame) {
			_ = write(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "invalid tunnel frame"})
			continue
		}
		if err := s.broker.Send(ActorAgent, agentID, frame.SessionID, marshalFrame(frame)); err != nil {
			// A browser close removes the broker lease immediately, while the
			// Agent's provider reader can still be unwinding and emit one final
			// `closed`/`error` frame. That frame belongs to an expired session and
			// must not tear down the Agent's transport; otherwise one normal
			// desktop disconnect poisons every following reconnect until the
			// Agent establishes a new tunnel.
			if errors.Is(err, ErrSessionExpired) {
				continue
			}
			if desktopTunnelFrame(frame) {
				s.metrics.desktopSessionErrors.Add(1)
			}
			if errors.Is(err, ErrFlowControl) {
				s.metrics.slowConsumers.Add(1)
			}
			// One session's failure (its byte budget, a slow reader, a lost
			// lease) ends that session only. Returning here used to drop the
			// whole Agent transport, taking every other session on the host
			// down with it and showing the host as unavailable.
			if write(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: err.Error()}) != nil {
				disconnect = "write failed after a session error"
				return
			}
			sessionErrors++
			if sessionErrors <= 3 || sessionErrors%100 == 0 {
				log.Printf("relay agent %s session %s ended: %v (agent stays connected)", agentID, frame.SessionID, err)
			}
			continue
		}
		s.metrics.queueDepth.Store(s.broker.QueueDepth())
		s.metrics.desktopQueueDepth.Store(s.broker.DesktopQueueDepth())
		s.metrics.rxBytes.Add(uint64(len(frame.Payload) + len(frame.Binary)))
		if desktopTunnelFrame(frame) {
			s.metrics.desktopBytesRX.Add(uint64(len(frame.Payload) + len(frame.Binary)))
		}
	}
}

func (s *Server) pumpAgent(ctx context.Context, agentID string, write func(protocol.TunnelFrame) error) {
	seen := map[string]struct{}{}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for _, session := range s.broker.Sessions() {
				if session.AgentID != agentID {
					continue
				}
				if _, ok := seen[session.SessionID]; ok {
					continue
				}
				seen[session.SessionID] = struct{}{}
				go s.pumpSession(ctx, ActorAgent, agentID, session.SessionID, write)
			}
			active := make(map[string]struct{})
			for _, session := range s.broker.Sessions() {
				if session.AgentID == agentID {
					active[session.SessionID] = struct{}{}
				}
			}
			for sessionID := range seen {
				if _, ok := active[sessionID]; !ok {
					delete(seen, sessionID)
				}
			}
		}
	}
}

func (s *Server) pumpSession(ctx context.Context, actor Actor, owner, sessionID string, write func(protocol.TunnelFrame) error) {
	defer s.refreshQueueMetrics()
	started := time.Now()
	firstDesktopByte := false
	desktopSession := s.broker.IsDesktopSession(sessionID)
	generation := s.broker.SessionGeneration(sessionID)
	for {
		raw, err := s.broker.Receive(ctx, actor, owner, sessionID)
		if err != nil {
			// A Panel close removes the broker lease immediately. The Agent still
			// owns the local provider socket, so explicitly forward the close
			// control frame before ending the pump. Without this, a Relay-backed
			// VNC socket could survive the browser disconnect and poison the next
			// warm reconnect with a stale TightVNC viewer.
			if actor == ActorAgent && errors.Is(err, ErrSessionExpired) {
				_ = write(protocol.TunnelFrame{Type: "close", SessionID: sessionID, Generation: generation})
			}
			if desktopSession && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
				s.metrics.desktopSessionErrors.Add(1)
			}
			return
		}
		s.metrics.queueDepth.Store(s.broker.QueueDepth())
		s.metrics.desktopQueueDepth.Store(s.broker.DesktopQueueDepth())
		frame, decodeErr := protocol.DecodeTunnelWire(raw)
		if decodeErr != nil {
			frame = protocol.TunnelFrame{Type: "data", SessionID: sessionID, Payload: append([]byte(nil), raw...)}
		}
		if desktopSession && desktopTunnelFrame(frame) && frame.Type == "data" {
			if !firstDesktopByte {
				firstDesktopByte = true
				s.metrics.desktopFirstByteMicros.Store(uint64(time.Since(started).Microseconds()))
			}
			s.metrics.desktopBytesTX.Add(uint64(len(frame.Payload) + len(frame.Binary)))
		}
		if write(frame) != nil {
			if !errors.Is(ctx.Err(), context.Canceled) {
				s.metrics.slowConsumers.Add(1)
			}
			if desktopSession && desktopTunnelFrame(frame) {
				s.metrics.desktopSessionErrors.Add(1)
			}
			return
		}
	}
}

type openRequest struct {
	UserID      string `json:"userId"`
	HostID      string `json:"hostId"`
	AgentID     string `json:"agentId"`
	ChannelType string `json:"channelType"`
	Target      string `json:"target,omitempty"`
	Mode        string `json:"mode,omitempty"`
	Transport   string `json:"transport,omitempty"`
}

func (s *Server) panelWebSocket(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || s.authenticatePanel(r) != nil {
		s.metrics.authFailures.Add(1)
		http.Error(w, "panel credential rejected", http.StatusUnauthorized)
		return
	}
	respHeader, binaryEnabled := protocol.TunnelBinaryResponseHeader(r.Header)
	ws, err := (&websocket.Upgrader{ReadBufferSize: 64 << 10, WriteBufferSize: 64 << 10, CheckOrigin: func(r *http.Request) bool {
		return r.Header.Get("Origin") == "" || r.Header.Get("Origin") == r.Header.Get("Host")
	}}).Upgrade(w, r, respHeader)
	if err != nil {
		s.metrics.connectFailures.Add(1)
		return
	}
	s.metrics.activePanels.Add(1)
	defer s.metrics.activePanels.Add(^uint64(0))
	defer ws.Close()
	defer s.refreshQueueMetrics()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	var writeMu sync.Mutex
	write := func(frame protocol.TunnelFrame) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = ws.SetWriteDeadline(time.Now().Add(s.writeTimeout))
		return protocol.WriteTunnelWS(ws, frame, binaryEnabled)
	}
	owned := map[string]string{}
	var ownedMu sync.Mutex
	defer func() {
		// A browser/tab can disappear without sending a protocol close frame.
		// Release every session owned by this Panel socket so queued data cannot
		// survive the transport and be mistaken for an active lease.
		ownedMu.Lock()
		ownedSessions := make(map[string]string, len(owned))
		for sessionID, userID := range owned {
			ownedSessions[sessionID] = userID
		}
		owned = map[string]string{}
		ownedMu.Unlock()
		for sessionID, userID := range ownedSessions {
			_ = s.broker.Close(ActorPanel, userID, sessionID)
		}
		s.refreshQueueMetrics()
	}()
	ws.SetReadLimit(s.readLimit)
	_ = ws.SetReadDeadline(time.Now().Add(90 * time.Second))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(90 * time.Second)) })
	for {
		frame, err := protocol.ReadTunnelWS(ws)
		if err != nil {
			return
		}
		_ = ws.SetReadDeadline(time.Now().Add(90 * time.Second))
		if frame.Type == "ping" {
			ownedMu.Lock()
			for sessionID, userID := range owned {
				_ = s.broker.Heartbeat(ActorPanel, userID, sessionID)
			}
			ownedMu.Unlock()
			if write(protocol.TunnelFrame{Type: "pong"}) != nil {
				return
			}
			continue
		}
		if frame.Type == "open" {
			var req openRequest
			if json.Unmarshal(frame.Payload, &req) != nil || req.UserID == "" || req.HostID == "" || req.AgentID == "" || req.ChannelType == "" {
				_ = write(protocol.TunnelFrame{Type: "error", RequestID: frame.RequestID, Error: "invalid relay open request"})
				continue
			}
			session, openErr := s.broker.OpenSessionWithGenerationMode(ctx, ActorPanel, req.UserID, req.HostID, req.AgentID, req.ChannelType, req.Target, req.Mode, transportKind(req.Transport), frame.Generation)
			if openErr != nil {
				_ = write(protocol.TunnelFrame{Type: "error", RequestID: frame.RequestID, Error: openErr.Error()})
				continue
			}
			ownedMu.Lock()
			owned[session.SessionID] = req.UserID
			ownedMu.Unlock()
			s.metrics.activeSessions.Add(1)
			desktop := desktopChannel(req.ChannelType) || strings.EqualFold(req.Transport, "vnc") || strings.EqualFold(req.Transport, "rdp")
			if desktop {
				s.metrics.desktopSessions.Add(1)
			}
			// Forward the purpose-bound open to the Agent through the broker. The
			// Panel receives its own acknowledgement below; the Agent must see the
			// generated Relay session ID so both directions share one lease.
			forward := frame
			forward.SessionID = session.SessionID
			if err := s.broker.Send(ActorPanel, req.UserID, session.SessionID, marshalFrame(forward)); err != nil {
				_ = s.broker.Close(ActorPanel, req.UserID, session.SessionID)
				ownedMu.Lock()
				delete(owned, session.SessionID)
				ownedMu.Unlock()
				_ = write(protocol.TunnelFrame{Type: "error", RequestID: frame.RequestID, Error: err.Error()})
				continue
			}
			go func(desktop bool) {
				s.pumpSession(ctx, ActorPanel, req.UserID, session.SessionID, write)
				s.metrics.activeSessions.Add(^uint64(0))
				if desktop {
					s.metrics.desktopSessions.Add(^uint64(0))
				}
			}(desktop)
			if write(protocol.TunnelFrame{Type: "open", SessionID: session.SessionID, RequestID: frame.RequestID, Generation: session.Generation, ChannelType: req.ChannelType, Purpose: frame.Purpose}) != nil {
				return
			}
			continue
		}
		if !validRelayFrame(frame) {
			_ = write(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "invalid tunnel frame"})
			continue
		}
		ownedMu.Lock()
		userID, ok := owned[frame.SessionID]
		ownedMu.Unlock()
		if !ok {
			_ = write(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "session ownership denied"})
			continue
		}
		if frame.Type == "close" {
			_ = s.broker.CloseWithGeneration(ActorPanel, userID, frame.SessionID, frame.Generation)
			ownedMu.Lock()
			delete(owned, frame.SessionID)
			ownedMu.Unlock()
			continue
		}
		if err := s.broker.Send(ActorPanel, userID, frame.SessionID, marshalFrame(frame)); err != nil {
			if errors.Is(err, ErrFlowControl) {
				s.metrics.slowConsumers.Add(1)
			}
			if desktopTunnelFrame(frame) {
				s.metrics.desktopSessionErrors.Add(1)
			}
			_ = write(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: err.Error()})
			return
		}
		s.metrics.queueDepth.Store(s.broker.QueueDepth())
		s.metrics.desktopQueueDepth.Store(s.broker.DesktopQueueDepth())
		s.metrics.rxBytes.Add(uint64(len(frame.Payload) + len(frame.Binary)))
		if desktopTunnelFrame(frame) {
			s.metrics.desktopBytesRX.Add(uint64(len(frame.Payload) + len(frame.Binary)))
		}
	}
}

func (s *Server) agentStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	agentID, hostID, err := s.authenticateAgent(r)
	if err != nil {
		s.rejectAgentCredential(w, err)
		return
	}
	// This request is intentionally long-lived. Scanner's per-line buffer
	// bounds each frame; a total-byte LimitReader would terminate healthy
	// sessions after an arbitrary amount of traffic.
	scanner := bufio.NewScanner(r.Body)
	scanner.Buffer(make([]byte, 4096), int(s.readLimit))
	if !scanner.Scan() {
		http.Error(w, "stream hello required", http.StatusBadRequest)
		return
	}
	var first protocol.TunnelFrame
	if json.Unmarshal(scanner.Bytes(), &first) != nil {
		http.Error(w, "invalid stream frame", http.StatusBadRequest)
		return
	}
	if first.Type != "hello" {
		if first.SessionID == "" {
			http.Error(w, "stream hello required", http.StatusBadRequest)
			return
		}
		if err := s.broker.Send(ActorAgent, agentID, first.SessionID, marshalFrame(first)); err != nil {
			http.Error(w, "session unavailable", http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	generation, err := s.broker.AttachAgentWithDevice(agentID, hostID, strings.TrimPrefix(r.Header.Get("Authorization"), "Agent "), strings.TrimSpace(r.Header.Get("X-V8-Device-ID")))
	if err != nil {
		s.rejectAgentCredential(w, err)
		return
	}
	defer func() {
		s.broker.DetachAgent(agentID, generation)
		s.refreshQueueMetrics()
	}()
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	// Keep request-body scanning and response flushing concurrent for HTTP/1.1
	// implementations that support full duplex; HTTPS/2 remains the primary
	// fallback transport.
	_ = http.NewResponseController(w).EnableFullDuplex()
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	write := func(frame protocol.TunnelFrame) error {
		raw, _ := json.Marshal(frame)
		if _, err := w.Write(append(raw, '\n')); err != nil {
			return err
		}
		if flusher != nil {
			flusher.Flush()
		}
		return nil
	}
	go s.pumpAgent(ctx, agentID, write)
	for scanner.Scan() {
		var frame protocol.TunnelFrame
		if json.Unmarshal(scanner.Bytes(), &frame) != nil {
			continue
		}
		if frame.Type == "ping" && frame.SessionID == "" {
			s.broker.HeartbeatAgent(agentID, generation)
			_ = write(protocol.TunnelFrame{Type: "pong"})
			continue
		}
		if !validRelayFrame(frame) {
			continue
		}
		if err := s.broker.Send(ActorAgent, agentID, frame.SessionID, marshalFrame(frame)); err != nil {
			if errors.Is(err, ErrFlowControl) {
				s.metrics.slowConsumers.Add(1)
			}
			return
		}
		s.metrics.queueDepth.Store(s.broker.QueueDepth())
	}
	_ = r.Body.Close()
}

func transportKind(value string) hostconnection.TransportKind {
	if value == "" {
		return hostconnection.TransportRelayWSS
	}
	return hostconnection.TransportKind(value)
}

func validRelayFrame(frame protocol.TunnelFrame) bool {
	return frame.SessionID != "" && frame.Type != "" && len(frame.Payload) <= 1<<20 && len(frame.Binary) <= 1<<20
}
func marshalFrame(frame protocol.TunnelFrame) []byte {
	raw, _, err := protocol.EncodeTunnelWire(frame)
	if err != nil {
		raw, _ = json.Marshal(frame)
	}
	return raw
}

func desktopTunnelFrame(frame protocol.TunnelFrame) bool {
	return desktopChannel(frame.ChannelType) || strings.EqualFold(frame.Purpose, "vnc") || strings.EqualFold(frame.Purpose, "rdp")
}

// readFailure says in plain words why reading from an Agent stopped.
func readFailure(err error) string {
	var closeErr *websocket.CloseError
	var netErr net.Error
	switch {
	case errors.As(err, &closeErr):
		return fmt.Sprintf("the agent closed the tunnel (code %d %s)", closeErr.Code, closeErr.Text)
	case errors.As(err, &netErr) && netErr.Timeout():
		return "no heartbeat for 90s (network stalled or the agent stopped)"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "the connection was cut (agent restarted or the network dropped)"
	default:
		return "read failed: " + err.Error()
	}
}
