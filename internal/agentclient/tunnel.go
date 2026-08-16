package agentclient

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/gorilla/websocket"
)

// RunTunnel establishes the Agent-owned WSS connection and reconnects with a
// bounded exponential delay. The callback receives only purpose-bound frames
// opened by the Panel after user/host authorization.
type TunnelHandler func(context.Context, protocol.TunnelFrame, func(protocol.TunnelFrame) error)

type TunnelStatus string

const (
	TunnelDisconnected       TunnelStatus = "disconnected"
	TunnelConnecting         TunnelStatus = "connecting"
	TunnelConnected          TunnelStatus = "connected"
	TunnelBackoff            TunnelStatus = "backoff"
	TunnelAuthenticationFail TunnelStatus = "authentication_failed"
)

// TunnelSupervisor owns the Agent tunnel lifecycle independently from
// heartbeat/metrics reporting. It makes connection state observable and
// ensures reconnects use the same bounded backoff in console and service mode.
type TunnelSupervisor struct {
	config    Config
	handle    TunnelHandler
	status    atomic.Value
	lastError atomic.Value
	cancel    context.CancelFunc
	done      chan struct{}
}

func NewTunnelSupervisor(config Config, handle TunnelHandler) *TunnelSupervisor {
	s := &TunnelSupervisor{config: config, handle: handle, done: make(chan struct{})}
	s.status.Store(TunnelDisconnected)
	s.lastError.Store("")
	return s
}

func (s *TunnelSupervisor) Start(parent context.Context) {
	if s == nil || s.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	s.cancel = cancel
	go func() {
		defer close(s.done)
		if err := s.run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			if s.Status() != TunnelAuthenticationFail {
				s.status.Store(TunnelDisconnected)
			}
		}
	}()
}

func (s *TunnelSupervisor) Stop() {
	if s == nil || s.cancel == nil {
		return
	}
	s.cancel()
	<-s.done
	s.status.Store(TunnelDisconnected)
}

func (s *TunnelSupervisor) Status() TunnelStatus {
	if s == nil {
		return TunnelDisconnected
	}
	value, _ := s.status.Load().(TunnelStatus)
	return value
}

func (s *TunnelSupervisor) LastError() string {
	if s == nil {
		return ""
	}
	value, _ := s.lastError.Load().(string)
	return value
}

func (s *TunnelSupervisor) run(ctx context.Context) error {
	if err := s.config.ValidateRegistered(); err != nil {
		s.status.Store(TunnelAuthenticationFail)
		return err
	}
	delay := time.Second
	for {
		s.status.Store(TunnelConnecting)
		err := runTunnelOnce(ctx, s.config, s.handle, func() { s.status.Store(TunnelConnected) })
		if err == nil || errors.Is(err, context.Canceled) {
			return err
		}
		s.lastError.Store(err.Error())
		if isAuthenticationError(err) {
			s.status.Store(TunnelAuthenticationFail)
		} else {
			s.status.Store(TunnelBackoff)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		if delay < 30*time.Second {
			delay *= 2
			if delay > 30*time.Second {
				delay = 30 * time.Second
			}
		}
	}
}

func isAuthenticationError(err error) bool {
	value := strings.ToLower(err.Error())
	return strings.Contains(value, "401") || strings.Contains(value, "unauthorized") || strings.Contains(value, "credential rejected")
}

func RunTunnel(ctx context.Context, config Config, handle TunnelHandler) error {
	supervisor := NewTunnelSupervisor(config, handle)
	supervisor.Start(ctx)
	<-ctx.Done()
	supervisor.Stop()
	return ctx.Err()
}

func runTunnelOnce(ctx context.Context, config Config, handle TunnelHandler, onConnected func()) error {
	tlsConfig, err := TLSConfig(config)
	if err != nil {
		return err
	}
	endpoint, err := tunnelURL(config)
	if err != nil {
		return err
	}
	if onConnected != nil {
		onConnected()
	}
	header := make(map[string][]string)
	header["Authorization"] = []string{"Agent " + config.Credential}
	dialer := websocket.Dialer{TLSClientConfig: tlsConfig, HandshakeTimeout: 15 * time.Second}
	ws, response, err := dialer.DialContext(ctx, endpoint, header)
	if response != nil && response.Body != nil {
		_ = response.Body.Close()
	}
	if err != nil {
		return err
	}
	defer ws.Close()
	ws.SetReadLimit(1 << 20)
	var writeMu sync.Mutex
	write := func(frame protocol.TunnelFrame) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = ws.SetWriteDeadline(time.Now().Add(15 * time.Second))
		return ws.WriteJSON(frame)
	}
	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()
	stopHeartbeat := make(chan struct{})
	defer close(stopHeartbeat)
	go func() {
		for {
			select {
			case <-ctx.Done():
				_ = ws.Close()
				return
			case <-stopHeartbeat:
				return
			case <-ticker.C:
				if write(protocol.TunnelFrame{Type: "ping"}) != nil {
					_ = ws.Close()
					return
				}
			}
		}
	}()
	for {
		_ = ws.SetReadDeadline(time.Now().Add(90 * time.Second))
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		var frame protocol.TunnelFrame
		if err := ws.ReadJSON(&frame); err != nil {
			return err
		}
		if frame.Type == "pong" {
			continue
		}
		if handle == nil {
			if err := write(protocol.TunnelFrame{Type: "error", SessionID: frame.SessionID, Error: "agent operation handler is unavailable"}); err != nil {
				return err
			}
			continue
		}
		// A tunnel is an ordered protocol stream. File open/begin/chunk/finalize
		// frames share session-local state and must be dispatched in wire order.
		handle(ctx, frame, write)
	}
}

func tunnelURL(config Config) (string, error) {
	u, err := url.Parse(config.PanelURL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", errors.New("panel URL must be HTTP or HTTPS")
	}
	if u.Scheme == "http" {
		if !config.AllowInsecureHTTP {
			return "", errors.New("HTTP panel URL requires allowInsecureHTTP")
		}
		u.Scheme = "ws"
	} else {
		u.Scheme = "wss"
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/agent/v4/tunnel"
	query := u.Query()
	query.Set("agentId", config.AgentID)
	query.Set("hostId", config.HostID)
	u.RawQuery = query.Encode()
	return u.String(), nil
}
