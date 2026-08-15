package agentclient

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/gorilla/websocket"
)

// RunTunnel establishes the Agent-owned WSS connection and reconnects with a
// bounded exponential delay. The callback receives only purpose-bound frames
// opened by the Panel after user/host authorization.
type TunnelHandler func(context.Context, protocol.TunnelFrame, func(protocol.TunnelFrame) error)

func RunTunnel(ctx context.Context, config Config, handle TunnelHandler) error {
	if err := config.ValidateRegistered(); err != nil {
		return err
	}
	delay := time.Second
	for {
		if err := runTunnelOnce(ctx, config, handle); err != nil && ctx.Err() == nil {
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
			continue
		}
		return ctx.Err()
	}
}

func runTunnelOnce(ctx context.Context, config Config, handle TunnelHandler) error {
	tlsConfig, err := TLSConfig(config)
	if err != nil {
		return err
	}
	endpoint, err := tunnelURL(config)
	if err != nil {
		return err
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
		go handle(ctx, frame, write)
	}
}

func tunnelURL(config Config) (string, error) {
	u, err := url.Parse(config.PanelURL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", errors.New("panel URL must be HTTPS")
	}
	u.Scheme = "wss"
	u.Path = strings.TrimRight(u.Path, "/") + "/agent/v4/tunnel"
	query := u.Query()
	query.Set("agentId", config.AgentID)
	query.Set("hostId", config.HostID)
	u.RawQuery = query.Encode()
	return u.String(), nil
}
