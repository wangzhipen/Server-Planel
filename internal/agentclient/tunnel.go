package agentclient

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/relay"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
)

// RunTunnel establishes the Agent-owned WS connection and reconnects with a
// bounded exponential delay. The callback receives only purpose-bound frames
// opened by the Panel after user/host authorization.
type TunnelHandler func(context.Context, protocol.TunnelFrame, func(protocol.TunnelFrame) error)

type TunnelStatus string

const relayCredentialRefreshWindow = time.Minute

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
	config        Config
	handle        TunnelHandler
	status        atomic.Value
	lastError     atomic.Value
	cancel        context.CancelFunc
	done          chan struct{}
	attemptMu     sync.Mutex
	attemptCancel context.CancelFunc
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

// Reconnect aborts the current tunnel attempt (if any) so the supervisor loop
// immediately establishes a fresh reverse tunnel. Used when a successful panel
// heartbeat reports that the panel no longer holds an active tunnel session.
func (s *TunnelSupervisor) Reconnect() {
	if s == nil {
		return
	}
	s.attemptMu.Lock()
	cancel := s.attemptCancel
	s.attemptMu.Unlock()
	if cancel != nil {
		cancel()
	}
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
		if len(s.config.RelayEndpoints) > 0 && relayCredentialNeedsRefresh(s.config.RelayCredential, time.Now().UTC()) {
			if err := s.refreshRelayCredential(ctx); err != nil {
				s.lastError.Store(string(remoteCode(err)))
				if isAuthenticationError(err) {
					s.status.Store(TunnelAuthenticationFail)
				} else {
					s.status.Store(TunnelBackoff)
				}
				if waitErr := waitTunnelBackoff(ctx, &delay); waitErr != nil {
					return waitErr
				}
				continue
			}
			s.lastError.Store("relay credential refreshed")
		}
		s.status.Store(TunnelConnecting)
		attemptCtx, attemptCancel := context.WithCancel(ctx)
		s.attemptMu.Lock()
		s.attemptCancel = attemptCancel
		s.attemptMu.Unlock()
		err := runTunnelOnce(attemptCtx, s.config, s.handle, func() {
			delay = time.Second
			s.status.Store(TunnelConnected)
		})
		s.attemptMu.Lock()
		s.attemptCancel = nil
		s.attemptMu.Unlock()
		attemptCancel()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, context.Canceled) {
			// Reconnect() cancelled this attempt; retry promptly without backoff.
			delay = time.Second
			s.status.Store(TunnelBackoff)
			continue
		}
		if err == nil {
			return nil
		}
		s.lastError.Store(string(remoteCode(err)))
		if isAuthenticationError(err) {
			// Signed Relay credentials survive a broker restart and are refreshed
			// proactively near expiry. A 401 remains a bounded recovery path for
			// revoked, rotated, or legacy opaque credentials.
			if len(s.config.RelayEndpoints) > 0 {
				if refreshErr := s.refreshRelayCredential(ctx); refreshErr == nil {
					s.lastError.Store("relay credential refreshed")
					s.status.Store(TunnelBackoff)
				} else {
					s.status.Store(TunnelAuthenticationFail)
				}
			} else {
				s.status.Store(TunnelAuthenticationFail)
			}
		} else {
			s.status.Store(TunnelBackoff)
		}
		if waitErr := waitTunnelBackoff(ctx, &delay); waitErr != nil {
			return waitErr
		}
	}
}

func waitTunnelBackoff(ctx context.Context, delay *time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(backoffDelay(*delay)):
	}
	if *delay < 30*time.Second {
		*delay *= 2
		if *delay > 30*time.Second {
			*delay = 30 * time.Second
		}
	}
	return nil
}

func relayCredentialNeedsRefresh(value string, now time.Time) bool {
	expires, ok := relay.CredentialExpiry(value)
	return ok && !now.Add(relayCredentialRefreshWindow).Before(expires)
}

func (s *TunnelSupervisor) refreshRelayCredential(ctx context.Context) error {
	var (
		identity protocol.Identity
		err      error
	)
	if s.config.Identity != nil {
		identity = *s.config.Identity
	} else {
		identity, err = Identity()
		if err != nil {
			return err
		}
	}
	client, err := NewHTTPClient(s.config)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	credential, err := RefreshRelayCredential(ctx, client, s.config, identity)
	if err != nil {
		return err
	}
	s.config.RelayCredential = credential
	return nil
}

func isAuthenticationError(err error) bool {
	value := strings.ToLower(err.Error())
	return strings.Contains(value, "401") || strings.Contains(value, "unauthorized") || strings.Contains(value, "credential rejected") || strings.Contains(value, "auth_failed") || strings.Contains(value, "authentication rejected")
}

func RunTunnel(ctx context.Context, config Config, handle TunnelHandler) error {
	supervisor := NewTunnelSupervisor(config, handle)
	supervisor.Start(ctx)
	<-ctx.Done()
	supervisor.Stop()
	return ctx.Err()
}

func runTunnelOnce(ctx context.Context, config Config, handle TunnelHandler, onConnected func()) error {
	return runTunnelOnceWithFallback(ctx, config, handle, onConnected)
}

func remoteCode(err error) remote.NetworkErrorCode {
	return remote.NetworkCode(err)
}

func backoffDelay(delay time.Duration) time.Duration {
	if delay <= 0 {
		return time.Second
	}
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return delay
	}
	value := float64(binary.BigEndian.Uint64(raw[:])%1000) / 1000
	return time.Duration(float64(delay) * (0.875 + value*0.25))
}

func tunnelURL(config Config) (string, error) {
	u, err := url.Parse(config.PanelURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", errors.New("panel URL must use HTTP or HTTPS")
	}
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/agent/v8/tunnel"
	query := u.Query()
	query.Set("agentId", config.AgentID)
	query.Set("hostId", config.HostID)
	u.RawQuery = query.Encode()
	return u.String(), nil
}
