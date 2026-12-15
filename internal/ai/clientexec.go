package ai

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Client execution channel (DA0, docs/ai-desktop-agent-design-2026-11.md §2):
// the Windows client keeps one WebSocket open to the panel for each signed-in
// person, and the panel's agent loop calls operations on that computer through
// it while a run goes on — no card and no new turn per call. The client
// enforces its own limits (granted folders, no elevation); the panel only
// routes. A device belongs to the user who signed it in, and a run reaches
// only that user's devices.

var (
	// ErrClientOffline: the device is not connected and did not come back in
	// time.
	ErrClientOffline = errors.New("这台电脑上的客户端没有连接到面板：请打开 Server Panel 客户端并保持登录")
	// ErrClientGone: the connection dropped while an operation was running;
	// the operation may or may not have finished on the computer.
	ErrClientGone   = errors.New("客户端在执行过程中断开了连接，这一步可能没有完成，请检查后再继续")
	errClientDevice = errors.New("设备标识无效")
	errClientBusy   = errors.New("客户端正在执行的操作太多，请稍后再试")
)

const (
	// clientExecResultLimit bounds one operation's result (chunks included).
	clientExecResultLimit = 16 << 20
	// clientExecInflight bounds operations waiting on one device.
	clientExecInflight = 64
	// clientExecWait is how long a run waits for a device that is offline
	// before the operation fails; the run shows "waiting for the client".
	clientExecWait = 10 * time.Minute
	// ClientExecPing is how often the panel pings a device; a device that
	// has not answered in ClientExecIdle is dropped.
	ClientExecPing = 25 * time.Second
	ClientExecIdle = 75 * time.Second
)

var clientDeviceID = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

// ClientFrame is one message on the channel, in either direction.
//
// Panel → client: {type: "exec", id, op, args}, {type: "cancel", id},
// {type: "ping"}.
// Client → panel: {type: "hello", device}, {type: "chunk", id, data},
// {type: "result", id, ok, data, error}, {type: "pong"}.
type ClientFrame struct {
	Type   string          `json:"type"`
	ID     string          `json:"id,omitempty"`
	Op     string          `json:"op,omitempty"`
	Args   json.RawMessage `json:"args,omitempty"`
	OK     bool            `json:"ok,omitempty"`
	Data   json.RawMessage `json:"data,omitempty"`
	Chunk  string          `json:"chunk,omitempty"`
	Error  string          `json:"error,omitempty"`
	Device *ClientDevice   `json:"device,omitempty"`
}

// ClientDevice is a connected client as it introduced itself.
type ClientDevice struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	OS      string `json:"os"`
	// Ops are the operations this client can run.
	Ops []string `json:"ops"`
	// Shells are the shells it found (pwsh, powershell, bash, cmd).
	Shells      []string `json:"shells,omitempty"`
	ConnectedAt string   `json:"connectedAt,omitempty"`
}

// ClientConn is the WebSocket as the hub needs it (gorilla's *Conn fits).
type ClientConn interface {
	ReadJSON(v any) error
	WriteJSON(v any) error
	Close() error
}

// ClientExecError is an operation the client ran and refused or failed; the
// message is the client's, safe to show and to hand to the model.
type ClientExecError struct{ Message string }

func (e *ClientExecError) Error() string { return e.Message }

type clientPending struct {
	result chan ClientFrame
	chunks strings.Builder
}

type clientSession struct {
	userID  string
	device  ClientDevice
	conn    ClientConn
	writeMu sync.Mutex
	mu      sync.Mutex
	pending map[string]*clientPending
	closed  chan struct{}
	once    sync.Once
}

func (c *clientSession) write(frame ClientFrame) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return c.conn.WriteJSON(frame)
}

func (c *clientSession) close() {
	c.once.Do(func() {
		close(c.closed)
		_ = c.conn.Close()
		c.mu.Lock()
		for id, pending := range c.pending {
			delete(c.pending, id)
			select {
			case pending.result <- ClientFrame{Type: "gone"}:
			default:
			}
		}
		c.mu.Unlock()
	})
}

// ClientHub routes operations to connected clients.
type ClientHub struct {
	mu       sync.Mutex
	sessions map[string]*clientSession // userID + "\x00" + deviceID
	// arrivals wakes runs waiting for a device to (re)connect.
	arrivals map[string]chan struct{}
	now      func() time.Time
}

func NewClientHub() *ClientHub {
	return &ClientHub{sessions: map[string]*clientSession{}, arrivals: map[string]chan struct{}{}, now: time.Now}
}

func clientKey(userID, deviceID string) string { return userID + "\x00" + deviceID }

// Serve runs one client connection until it closes: the first frame must be
// hello. A newer connection of the same device replaces an older one.
func (h *ClientHub) Serve(ctx context.Context, userID string, conn ClientConn) error {
	var hello ClientFrame
	if err := conn.ReadJSON(&hello); err != nil {
		_ = conn.Close()
		return err
	}
	if hello.Type != "hello" || hello.Device == nil || !clientDeviceID.MatchString(hello.Device.ID) {
		_ = conn.WriteJSON(ClientFrame{Type: "error", Error: errClientDevice.Error()})
		_ = conn.Close()
		return errClientDevice
	}
	device := *hello.Device
	device.Name = clipText(strings.TrimSpace(device.Name), 80)
	device.Version = clipText(strings.TrimSpace(device.Version), 40)
	device.OS = clipText(strings.TrimSpace(device.OS), 80)
	device.Ops = cleanNames(device.Ops, 200)
	device.Shells = cleanNames(device.Shells, 8)
	device.ConnectedAt = h.now().UTC().Format(time.RFC3339)
	session := &clientSession{userID: userID, device: device, conn: conn, pending: map[string]*clientPending{}, closed: make(chan struct{})}
	key := clientKey(userID, device.ID)
	h.mu.Lock()
	previous := h.sessions[key]
	h.sessions[key] = session
	if wake, ok := h.arrivals[key]; ok {
		close(wake)
		delete(h.arrivals, key)
	}
	h.mu.Unlock()
	if previous != nil {
		previous.close()
	}
	defer func() {
		session.close()
		h.mu.Lock()
		if h.sessions[key] == session {
			delete(h.sessions, key)
		}
		h.mu.Unlock()
	}()
	if err := session.write(ClientFrame{Type: "welcome"}); err != nil {
		return err
	}
	go func() {
		ticker := time.NewTicker(ClientExecPing)
		defer ticker.Stop()
		for {
			select {
			case <-session.closed:
				return
			case <-ctx.Done():
				session.close()
				return
			case <-ticker.C:
				if session.write(ClientFrame{Type: "ping"}) != nil {
					session.close()
					return
				}
			}
		}
	}()
	for {
		var frame ClientFrame
		if err := conn.ReadJSON(&frame); err != nil {
			return nil
		}
		switch frame.Type {
		case "chunk", "result":
			session.mu.Lock()
			pending := session.pending[frame.ID]
			if pending != nil && frame.Type == "chunk" {
				if pending.chunks.Len()+len(frame.Chunk) > clientExecResultLimit {
					delete(session.pending, frame.ID)
					pending.result <- ClientFrame{Type: "result", Error: "结果太大，超过 16 MB"}
					pending = nil
				} else {
					pending.chunks.WriteString(frame.Chunk)
				}
			}
			if pending != nil && frame.Type == "result" {
				delete(session.pending, frame.ID)
				if pending.chunks.Len() > 0 && len(frame.Data) == 0 {
					frame.Data = json.RawMessage(pending.chunks.String())
				}
				pending.result <- frame
			}
			session.mu.Unlock()
		}
	}
}

// Devices are the user's connected clients, newest first.
func (h *ClientHub) Devices(userID string) []ClientDevice {
	h.mu.Lock()
	defer h.mu.Unlock()
	result := []ClientDevice{}
	for _, session := range h.sessions {
		if session.userID == userID {
			result = append(result, session.device)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ConnectedAt > result[j].ConnectedAt })
	return result
}

// Device is one of the user's connected clients.
func (h *ClientHub) Device(userID, deviceID string) (ClientDevice, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	session, ok := h.sessions[clientKey(userID, deviceID)]
	if !ok {
		return ClientDevice{}, false
	}
	return session.device, true
}

// session is the device's connection, waiting for it (and telling the run)
// when it is offline.
func (h *ClientHub) session(ctx context.Context, userID, deviceID string) (*clientSession, error) {
	if !clientDeviceID.MatchString(deviceID) {
		return nil, errClientDevice
	}
	key := clientKey(userID, deviceID)
	deadline := time.NewTimer(clientExecWait)
	defer deadline.Stop()
	announced := false
	for {
		h.mu.Lock()
		session := h.sessions[key]
		var wake chan struct{}
		if session == nil {
			wake = h.arrivals[key]
			if wake == nil {
				wake = make(chan struct{})
				h.arrivals[key] = wake
			}
		}
		h.mu.Unlock()
		if session != nil {
			if announced {
				EmitRunStatus(ctx, "client_back", map[string]any{"deviceId": deviceID})
			}
			return session, nil
		}
		if !announced {
			announced = true
			EmitRunStatus(ctx, "client_waiting", map[string]any{"deviceId": deviceID, "waitSeconds": int(clientExecWait / time.Second)})
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline.C:
			return nil, ErrClientOffline
		case <-wake:
		}
	}
}

// Exec runs one operation on the user's device and decodes its data into
// out (when out is not nil). A cancelled context cancels it on the device.
func (h *ClientHub) Exec(ctx context.Context, userID, deviceID, op string, args any, out any) error {
	if h == nil {
		return ErrClientOffline
	}
	session, err := h.session(ctx, userID, deviceID)
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(args)
	if err != nil {
		return err
	}
	raw := make([]byte, 12)
	_, _ = rand.Read(raw)
	id := hex.EncodeToString(raw)
	pending := &clientPending{result: make(chan ClientFrame, 1)}
	session.mu.Lock()
	if len(session.pending) >= clientExecInflight {
		session.mu.Unlock()
		return errClientBusy
	}
	session.pending[id] = pending
	session.mu.Unlock()
	forget := func() {
		session.mu.Lock()
		delete(session.pending, id)
		session.mu.Unlock()
	}
	if err := session.write(ClientFrame{Type: "exec", ID: id, Op: op, Args: encoded}); err != nil {
		forget()
		session.close()
		return ErrClientGone
	}
	select {
	case <-ctx.Done():
		forget()
		_ = session.write(ClientFrame{Type: "cancel", ID: id})
		return ctx.Err()
	case frame := <-pending.result:
		if frame.Type == "gone" {
			return ErrClientGone
		}
		if !frame.OK {
			message := strings.TrimSpace(frame.Error)
			if message == "" {
				message = "客户端没有完成这个操作"
			}
			return &ClientExecError{Message: clipText(message, 2000)}
		}
		if out == nil || len(frame.Data) == 0 {
			return nil
		}
		if err := json.Unmarshal(frame.Data, out); err != nil {
			return fmt.Errorf("客户端返回的结果无法解析：%s", err.Error())
		}
		return nil
	}
}

func cleanNames(values []string, limit int) []string {
	result := []string{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" && len(value) <= 64 && len(result) < limit {
			result = append(result, value)
		}
	}
	return result
}

// Run status from inside a tool: the stream registers a sink so a tool that
// waits (for a client to come back, say) can tell the page why.

type runStatusKey struct{}

// RunStatusSink receives a status event for the run's stream.
type RunStatusSink func(status string, result map[string]any)

// WithRunStatus attaches a sink for EmitRunStatus.
func WithRunStatus(ctx context.Context, sink RunStatusSink) context.Context {
	return context.WithValue(ctx, runStatusKey{}, sink)
}

// EmitRunStatus sends a status event to the run's stream, when it has one.
func EmitRunStatus(ctx context.Context, status string, result map[string]any) {
	if ctx == nil {
		return
	}
	if sink, ok := ctx.Value(runStatusKey{}).(RunStatusSink); ok && sink != nil {
		sink(status, result)
	}
}

// Clients is the service's channel to its users' Windows clients.
func (s *Service) Clients() *ClientHub {
	s.clientsOnce.Do(func() {
		if s.clients == nil {
			s.clients = NewClientHub()
		}
	})
	return s.clients
}

// The conversation's working folder and the client it runs in (DA1).

type activeWorkspaceKey struct{}
type clientDeviceKey struct{}

// WithActiveWorkspace names the workspace a run works in when a tool call
// names none.
func WithActiveWorkspace(ctx context.Context, workspaceID string) context.Context {
	return context.WithValue(ctx, activeWorkspaceKey{}, workspaceID)
}

// ActiveWorkspace is the run's working folder, "" for none.
func ActiveWorkspace(ctx context.Context) string {
	value, _ := ctx.Value(activeWorkspaceKey{}).(string)
	return value
}

// WithClientDevice names the user's computer the run was started from.
func WithClientDevice(ctx context.Context, deviceID string) context.Context {
	return context.WithValue(ctx, clientDeviceKey{}, deviceID)
}

// ClientDeviceOf is the computer the run was started from, "" when it was
// not started in the Windows client.
func ClientDeviceOf(ctx context.Context) string {
	value, _ := ctx.Value(clientDeviceKey{}).(string)
	return value
}
