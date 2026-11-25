// Package terminal owns the authenticated WebShell transport and SSH PTY lifecycle.
package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/gorilla/websocket"
)

const sessionCookie = "panel_v4_session"

type Handler struct {
	Auth              *auth.Service
	Service           *Service
	Connections       *remoteConnectionCounter
	HeartbeatInterval time.Duration
	Audit             audit.Recorder
}

func (h *Handler) heartbeatInterval() time.Duration {
	if h != nil && h.HeartbeatInterval > 0 {
		return h.HeartbeatInterval
	}
	return 25 * time.Second
}

type remoteConnectionCounter struct {
	mu      sync.Mutex
	clients map[string]int
}

func NewConnectionCounter() *remoteConnectionCounter {
	return &remoteConnectionCounter{clients: map[string]int{}}
}

func (c *remoteConnectionCounter) add(userID string) func() {
	if c == nil {
		return func() {}
	}
	c.mu.Lock()
	c.clients[userID]++
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		if c.clients[userID] <= 1 {
			delete(c.clients, userID)
		} else {
			c.clients[userID]--
		}
		c.mu.Unlock()
	}
}

func (h *Handler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if h == nil || h.Auth == nil || h.Service == nil {
		http.Error(writer, "WebShell is unavailable", http.StatusServiceUnavailable)
		return
	}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		http.Error(writer, "authentication is required", http.StatusUnauthorized)
		return
	}
	user, err := h.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		http.Error(writer, "authentication is required", http.StatusUnauthorized)
		return
	}
	session, err := h.Auth.Session(request.Context(), cookie.Value)
	if err != nil {
		http.Error(writer, "authentication is required", http.StatusUnauthorized)
		return
	}
	hostID, hostErr := resolveHostID(request.URL.Path, session.SelectedHostID, request.URL.Query().Get("hostId"))
	if hostErr != nil {
		http.Error(writer, "the selected host is required", http.StatusConflict)
		return
	}
	columns, rows := terminalSize(request.URL.Query())
	liveSession, err := h.Service.Open(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, hostID, columns, rows)
	if err != nil {
		status := http.StatusBadGateway
		message := "SSH connection failed"
		if errors.Is(err, remote.ErrUnauthorized) {
			status, message = http.StatusForbidden, "access to this host is denied"
		} else if errors.Is(err, remote.ErrAgentChannelRequired) {
			status, message = http.StatusConflict, "this host requires an Agent channel"
		} else if errors.Is(err, remote.ErrTimeout) {
			status = http.StatusGatewayTimeout
		}
		http.Error(writer, message, status)
		return
	}
	defer liveSession.Close()
	terminal := liveSession.Terminal

	upgrader := websocket.Upgrader{ReadBufferSize: 4096, WriteBufferSize: 4096, CheckOrigin: sameOrigin}
	ws, err := upgrader.Upgrade(writer, request, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	audit.RecordBestEffort(request.Context(), h.Audit, audit.Event{UserID: user.ID, Username: user.Username, Role: user.Role, Action: "terminal.direct.session.open", HostID: hostID, Target: "webshell", Outcome: "success", Message: "terminal session opened"})
	defer func() {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer closeCancel()
		audit.RecordBestEffort(closeCtx, h.Audit, audit.Event{UserID: user.ID, Username: user.Username, Role: user.Role, Action: "terminal.direct.session.close", HostID: hostID, Target: "webshell", Outcome: "success", Message: "terminal session closed"})
	}()
	decrement := h.Connections.add(user.ID)
	defer decrement()
	ws.SetReadLimit(64 * 1024)
	_ = ws.SetReadDeadline(time.Now().Add(90 * time.Second))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(90 * time.Second)) })

	if err := ws.WriteJSON(map[string]string{"type": "opened", "transport": "Direct SSH"}); err != nil {
		return
	}
	var writeMu sync.Mutex
	stopHeartbeat := make(chan struct{})
	defer close(stopHeartbeat)
	go func() {
		ticker := time.NewTicker(h.heartbeatInterval())
		defer ticker.Stop()
		for {
			select {
			case <-stopHeartbeat:
				return
			case <-ticker.C:
				writeMu.Lock()
				_ = ws.SetWriteDeadline(time.Now().Add(15 * time.Second))
				err := ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(15*time.Second))
				writeMu.Unlock()
				if err != nil {
					return
				}
			}
		}
	}()
	writeOutput := func(data []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = ws.SetWriteDeadline(time.Now().Add(15 * time.Second))
		return ws.WriteJSON(map[string]string{"type": "output", "data": string(data)})
	}
	outputDone := make(chan struct{})
	go func() {
		defer close(outputDone)
		buffer := make([]byte, 32*1024)
		var carry []byte
		for {
			n, readErr := terminal.Output().Read(buffer)
			if n > 0 {
				chunk := buffer[:n]
				if len(carry) > 0 {
					chunk = append(carry, chunk...)
					carry = nil
				}
				// Hold back up to 3 trailing bytes if they form an incomplete UTF-8 sequence.
				cut := len(chunk)
				for back := 1; back <= 3 && back <= cut; back++ {
					if utf8.RuneStart(chunk[cut-back]) {
						if !utf8.FullRune(chunk[cut-back:]) {
							carry = append([]byte(nil), chunk[cut-back:]...)
							cut -= back
						}
						break
					}
				}
				if cut > 0 && writeOutput(chunk[:cut]) != nil {
					return
				}
			}
			if readErr != nil {
				if len(carry) > 0 {
					_ = writeOutput(carry)
				}
				writeMu.Lock()
				_ = ws.WriteJSON(map[string]string{"type": "closed", "reason": "terminal output ended"})
				writeMu.Unlock()
				_ = ws.Close()
				return
			}
		}
	}()
	for {
		messageType, payload, readErr := ws.ReadMessage()
		if readErr != nil || messageType != websocket.TextMessage {
			break
		}
		_ = ws.SetReadDeadline(time.Now().Add(90 * time.Second))
		var message struct {
			Type string `json:"type"`
			Data string `json:"data"`
			Cols int    `json:"cols"`
			Rows int    `json:"rows"`
		}
		if json.Unmarshal(payload, &message) != nil {
			continue
		}
		switch message.Type {
		case "input":
			_, _ = terminal.Input().Write([]byte(message.Data))
		case "resize":
			cols, rows := message.Cols, message.Rows
			if cols >= 1 && cols <= 500 && rows >= 1 && rows <= 500 {
				_ = terminal.Resize(cols, rows)
			}
		case "ping":
			writeMu.Lock()
			_ = ws.SetWriteDeadline(time.Now().Add(15 * time.Second))
			_ = ws.WriteJSON(map[string]string{"type": "pong"})
			writeMu.Unlock()
		}
	}
	_ = terminal.Close()
	_ = ws.Close()
	select {
	case <-outputDone:
	case <-time.After(16 * time.Second):
	}
}

// resolveHostID keeps the WebShell contract tied to the server-side selected
// host while allowing the V8 WebSocket guard to pass an explicit, independently
// authorized host context. Browser clients do not mutate the auth session merely
// by changing the workspace host; the guard performs the authoritative check.
func resolveHostID(path, selectedHostID, requestedHostID string) (string, error) {
	selectedHostID = strings.TrimSpace(selectedHostID)
	requestedHostID = strings.TrimSpace(requestedHostID)
	if strings.HasPrefix(path, "/ws/v8/") {
		if requestedHostID == "" {
			return "", errors.New("host id is required")
		}
		return requestedHostID, nil
	}
	if selectedHostID == "" || (requestedHostID != "" && requestedHostID != selectedHostID) {
		return "", errors.New("selected host mismatch")
	}
	return selectedHostID, nil
}

func terminalSize(values url.Values) (int, int) {
	columns, rows := 120, 40
	if parsed, err := strconv.Atoi(values.Get("cols")); err == nil && parsed >= 1 && parsed <= 500 {
		columns = parsed
	}
	if parsed, err := strconv.Atoi(values.Get("rows")); err == nil && parsed >= 1 && parsed <= 500 {
		rows = parsed
	}
	return columns, rows
}

func sameOrigin(request *http.Request) bool {
	origin := request.Header.Get("Origin")
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	return err == nil && parsed.Host == request.Host
}
