package agentclient

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/gorilla/websocket"
)

type TunnelTransport string

const (
	DirectPanelTransport TunnelTransport = "direct-panel-ws"
	RelayWSSTransport    TunnelTransport = "relay-wss"
	RelayHTTPTransport   TunnelTransport = "relay-https"
)

type TunnelAttempt struct {
	Transport TunnelTransport
	Endpoint  string
	Code      remote.NetworkErrorCode
}

// runTunnelOnce tries the direct Panel endpoint first, then each configured
// Relay over WSS and HTTPS streaming. A failed WebSocket upgrade is a
// transport event, not a permanent Agent offline state.
func runTunnelOnceWithFallback(ctx context.Context, config Config, handle TunnelHandler, onConnected func()) error {
	direct, err := tunnelURL(config)
	if err != nil {
		return err
	}
	attempts := make([]TunnelAttempt, 0, 1+len(config.RelayEndpoints)*2)
	if !config.RelayOnly {
		attempts = append(attempts, TunnelAttempt{Transport: DirectPanelTransport, Endpoint: direct})
	}
	for _, raw := range config.RelayEndpoints {
		parsed, parseErr := remote.ValidateRelayEndpoint(raw)
		if parseErr != nil {
			attempts = append(attempts, TunnelAttempt{Transport: RelayWSSTransport, Endpoint: raw, Code: remote.RelayUnavailable})
			continue
		}
		wsURL := relayAgentURL(parsed, "/relay/v8/agent/tunnel", "wss", config)
		httpURL := relayAgentURL(parsed, "/relay/v8/agent/stream", "https", config)
		attempts = append(attempts, TunnelAttempt{Transport: RelayWSSTransport, Endpoint: wsURL}, TunnelAttempt{Transport: RelayHTTPTransport, Endpoint: httpURL})
	}
	var last error
	for _, attempt := range attempts {
		if err := ctx.Err(); err != nil {
			return err
		}
		var runErr error
		switch attempt.Transport {
		case RelayHTTPTransport:
			runErr = runTunnelHTTPStream(ctx, config, attempt.Endpoint, handle, onConnected)
		default:
			runErr = runTunnelWebSocket(ctx, config, attempt.Endpoint, handle, onConnected)
		}
		if runErr == nil || errors.Is(runErr, context.Canceled) {
			return runErr
		}
		last = runErr
	}
	if last == nil {
		last = errors.New("no tunnel transport is configured")
	}
	return last
}

func relayURL(endpoint url.URL, path, scheme string) string {
	endpoint.Scheme = scheme
	endpoint.Path = strings.TrimRight(endpoint.Path, "/") + path
	endpoint.RawQuery = ""
	return endpoint.String()
}

func relayAgentURL(endpoint url.URL, path, scheme string, config Config) string {
	value := relayURL(endpoint, path, scheme)
	u, err := url.Parse(value)
	if err != nil {
		return value
	}
	query := u.Query()
	query.Set("agentId", config.AgentID)
	query.Set("hostId", config.HostID)
	u.RawQuery = query.Encode()
	return u.String()
}

func relayCredential(config Config) string {
	if strings.TrimSpace(config.RelayCredential) != "" {
		return config.RelayCredential
	}
	// Older enrolled Agents have only one credential. Keep them operational
	// during migration; new enrollment responses always carry a Relay-only
	// credential and production policy can require this field at rollout.
	return config.Credential
}

// tunnelCredential picks the credential the endpoint verifies: Relay
// endpoints check the Relay-only credential, while the Panel's own tunnel
// checks the device credential like every other Agent request.
func tunnelCredential(config Config, endpoint string) string {
	if relayEndpointURL(endpoint) {
		return relayCredential(config)
	}
	return config.Credential
}

func relayDeviceID(config Config) (string, error) {
	if config.Identity != nil && strings.TrimSpace(config.Identity.MachineID) != "" {
		return strings.TrimSpace(config.Identity.MachineID), nil
	}
	identity, err := Identity()
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(identity.MachineID) == "" {
		return "", errors.New("relay device identity is unavailable")
	}
	return strings.TrimSpace(identity.MachineID), nil
}

func relayEndpointURL(endpoint string) bool {
	parsed, err := url.Parse(endpoint)
	return err == nil && strings.Contains(parsed.Path, "/relay/v8/")
}

func runTunnelWebSocket(ctx context.Context, config Config, endpoint string, handle TunnelHandler, onConnected func()) error {
	header := http.Header{}
	header.Set("Authorization", "Agent "+tunnelCredential(config, endpoint))
	header.Set("X-V8-Actor", "agent")
	header.Set("X-V8-Audience", "relay-agent")
	header.Set("X-V8-Scope", "tunnel:agent")
	header.Set(protocol.TunnelEncodingHeader, protocol.TunnelEncodingBinaryV1)
	if strings.TrimSpace(config.RelayCredential) != "" && relayEndpointURL(endpoint) {
		deviceID, err := relayDeviceID(config)
		if err != nil {
			return err
		}
		header.Set("X-V8-Device-ID", deviceID)
	}
	dialer, dialerErr := relayWebSocketDialer(config)
	if dialerErr != nil {
		return dialerErr
	}
	ws, response, err := dialer.DialContext(ctx, endpoint, header)
	binaryEnabled := response != nil && protocol.AcceptsBinaryTunnel(response.Header)
	if response != nil && response.Body != nil {
		_ = response.Body.Close()
	}
	if err != nil {
		if response != nil && (response.StatusCode == http.StatusBadRequest || response.StatusCode == http.StatusUpgradeRequired || response.StatusCode == http.StatusMethodNotAllowed) {
			return &remote.NetworkError{Code: remote.WSBlocked, Err: errors.New("websocket upgrade rejected")}
		}
		return &remote.NetworkError{Code: remote.NetworkCode(err), Err: err}
	}
	return serveTunnelWebSocketWithEncoding(ctx, config, ws, handle, onConnected, binaryEnabled)
}

// relayWebSocketDialer mirrors the Agent HTTP transport's proxy and explicit
// trust policy. This keeps WSS and HTTPS fallback on the same TLS boundary;
// TrustedCAPEM extends the trust store without ever disabling verification.
func relayWebSocketDialer(config Config) (websocket.Dialer, error) {
	transport, err := remote.NewHTTPTransport(remote.ProxyConfig{URL: config.ProxyURL, NoProxy: config.NoProxy, TrustedCAPEM: config.TrustedCAPEM})
	if err != nil {
		return websocket.Dialer{}, err
	}
	return websocket.Dialer{HandshakeTimeout: 15 * time.Second, ReadBufferSize: 64 << 10, WriteBufferSize: 64 << 10, Proxy: transport.Proxy, TLSClientConfig: transport.TLSClientConfig}, nil
}

func serveTunnelWebSocket(ctx context.Context, config Config, ws *websocket.Conn, handle TunnelHandler, onConnected func()) error {
	return serveTunnelWebSocketWithEncoding(ctx, config, ws, handle, onConnected, false)
}

func serveTunnelWebSocketWithEncoding(ctx context.Context, config Config, ws *websocket.Conn, handle TunnelHandler, onConnected func(), binaryEnabled bool) error {
	if ws == nil {
		return &remote.NetworkError{Code: remote.TCPFailed, Err: errors.New("tunnel connection is nil")}
	}
	connectionCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer ws.Close()
	if onConnected != nil {
		onConnected()
	}
	ws.SetReadLimit(1 << 20)
	var writeMu sync.Mutex
	write := func(frame protocol.TunnelFrame) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = ws.SetWriteDeadline(time.Now().Add(15 * time.Second))
		return protocol.WriteTunnelWS(ws, frame, binaryEnabled)
	}
	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()
	stopHeartbeat := make(chan struct{})
	defer close(stopHeartbeat)
	go func() {
		for {
			select {
			case <-connectionCtx.Done():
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
		case <-connectionCtx.Done():
			return connectionCtx.Err()
		default:
		}
		frame, err := protocol.ReadTunnelWS(ws)
		if err != nil {
			if connectionCtx.Err() != nil {
				return connectionCtx.Err()
			}
			return &remote.NetworkError{Code: remote.NetworkCode(err), Err: err}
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
		handle(connectionCtx, frame, write)
	}
}

// runTunnelHTTPStream is an NDJSON half-duplex fallback used when an
// enterprise network blocks WebSocket Upgrade. The server can keep the HTTP
// response open and emit one TunnelFrame per line while the request body
// carries Agent frames in the opposite direction.
func runTunnelHTTPStream(ctx context.Context, config Config, endpoint string, handle TunnelHandler, onConnected func()) error {
	connectionCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	initial, _ := json.Marshal(protocol.TunnelFrame{Type: "hello", RequestID: tunnelRequestID(), ChannelType: "agent", Purpose: "agent"})
	initial = append(initial, '\n')
	pipeReader, pipeWriter := io.Pipe()
	request, err := http.NewRequestWithContext(connectionCtx, http.MethodPost, endpoint, pipeReader)
	if err != nil {
		_ = pipeReader.Close()
		_ = pipeWriter.Close()
		return err
	}
	request.Header.Set("Content-Type", "application/x-ndjson")
	request.Header.Set("Accept", "application/x-ndjson")
	request.Header.Set("Authorization", "Agent "+tunnelCredential(config, endpoint))
	request.Header.Set("X-V8-Actor", "agent")
	request.Header.Set("X-V8-Audience", "relay-agent")
	request.Header.Set("X-V8-Scope", "tunnel:agent")
	if strings.TrimSpace(config.RelayCredential) != "" && relayEndpointURL(endpoint) {
		deviceID, err := relayDeviceID(config)
		if err != nil {
			_ = pipeReader.Close()
			_ = pipeWriter.Close()
			return err
		}
		request.Header.Set("X-V8-Device-ID", deviceID)
	}
	baseClient, err := NewHTTPClient(config)
	if err != nil {
		_ = pipeReader.Close()
		_ = pipeWriter.Close()
		return err
	}
	streamTransport, ok := baseClient.Transport.(*http.Transport)
	if ok {
		streamTransport = streamTransport.Clone()
		streamTransport.ResponseHeaderTimeout = 20 * time.Second
		defer streamTransport.CloseIdleConnections()
	}
	client := &http.Client{Transport: streamTransport, Timeout: 0}
	if streamTransport == nil {
		client.Transport = baseClient.Transport
	}
	var pipeOnce sync.Once
	stopWriter := make(chan struct{})
	closePipe := func(pipeErr error) {
		pipeOnce.Do(func() {
			if pipeErr != nil {
				_ = pipeWriter.CloseWithError(pipeErr)
			} else {
				_ = pipeWriter.Close()
			}
		})
	}
	go func() {
		if _, writeErr := pipeWriter.Write(initial); writeErr != nil {
			return
		}
		select {
		case <-connectionCtx.Done():
			closePipe(connectionCtx.Err())
		case <-stopWriter:
			closePipe(nil)
		}
	}()
	response, err := client.Do(request)
	if err != nil {
		close(stopWriter)
		closePipe(err)
		if connectionCtx.Err() != nil {
			return connectionCtx.Err()
		}
		return &remote.NetworkError{Code: remote.NetworkCode(err), Err: err}
	}
	defer response.Body.Close()
	defer func() {
		close(stopWriter)
		closePipe(nil)
	}()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		if response.StatusCode == http.StatusUpgradeRequired || response.StatusCode == http.StatusMethodNotAllowed {
			return &remote.NetworkError{Code: remote.WSBlocked, Err: errors.New("stream fallback rejected")}
		}
		if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
			return &remote.NetworkError{Code: remote.AuthFailed, Err: errors.New("stream authentication rejected")}
		}
		return &remote.NetworkError{Code: remote.RelayUnavailable, Err: fmt.Errorf("stream status %d", response.StatusCode)}
	}
	if onConnected != nil {
		onConnected()
	}
	var writeMu sync.Mutex
	write := func(frame protocol.TunnelFrame) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		payload, marshalErr := json.Marshal(frame)
		if marshalErr != nil {
			return marshalErr
		}
		payload = append(payload, '\n')
		_, writeErr := pipeWriter.Write(payload)
		return writeErr
	}
	var lastActivity int64 = time.Now().UnixNano()
	heartbeatStop := make(chan struct{})
	defer close(heartbeatStop)
	go func() {
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-heartbeatStop:
				return
			case <-connectionCtx.Done():
				return
			case <-ticker.C:
				if time.Since(time.Unix(0, atomic.LoadInt64(&lastActivity))) > 75*time.Second {
					timeoutErr := errors.New("tunnel stream heartbeat timeout")
					closePipe(timeoutErr)
					_ = response.Body.Close()
					return
				}
				if err := write(protocol.TunnelFrame{Type: "ping"}); err != nil {
					closePipe(err)
					return
				}
			}
		}
	}()
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 4<<10), 1<<20)
	for scanner.Scan() {
		atomic.StoreInt64(&lastActivity, time.Now().UnixNano())
		var frame protocol.TunnelFrame
		if err := json.Unmarshal(scanner.Bytes(), &frame); err != nil {
			return &remote.NetworkError{Code: remote.TCPFailed, Err: errors.New("invalid tunnel stream frame")}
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
		handle(connectionCtx, frame, write)
	}
	if err := scanner.Err(); err != nil {
		return &remote.NetworkError{Code: remote.TCPFailed, Err: err}
	}
	return io.EOF
}

func tunnelRequestID() string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return ""
	}
	return fmt.Sprintf("%x", binary.BigEndian.Uint64(raw[:]))
}
