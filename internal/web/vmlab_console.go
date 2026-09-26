package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/vmlab"
	"github.com/gorilla/websocket"
)

type v8WebSocketUserKey struct{}

func v8WebSocketUser(ctx context.Context) (hosts.User, bool) {
	user, ok := ctx.Value(v8WebSocketUserKey{}).(hosts.User)
	return user, ok && strings.TrimSpace(user.ID) != ""
}

type vmlabConsoleHandler struct {
	Service  *vmlab.Service
	Audit    audit.Recorder
	Sessions *vmlabConsoleLimiter
}

type vmlabConsoleLimiter struct {
	mu          sync.Mutex
	perInstance int
	totalLimit  int
	total       int
	active      map[string]int
}

func newVMLabConsoleLimiter(perInstance, total int) *vmlabConsoleLimiter {
	if perInstance < 1 {
		perInstance = 1
	}
	if total < perInstance {
		total = perInstance
	}
	return &vmlabConsoleLimiter{perInstance: perInstance, totalLimit: total, active: make(map[string]int)}
}

func (l *vmlabConsoleLimiter) acquire(instanceID string) bool {
	if l == nil || instanceID == "" {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.total >= l.totalLimit || l.active[instanceID] >= l.perInstance {
		return false
	}
	l.active[instanceID]++
	l.total++
	return true
}

func (l *vmlabConsoleLimiter) release(instanceID string) {
	if l == nil || instanceID == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active[instanceID] <= 1 {
		if l.active[instanceID] == 1 {
			l.total--
		}
		delete(l.active, instanceID)
		return
	}
	l.active[instanceID]--
	l.total--
}

func (h *vmlabConsoleHandler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	user, ok := v8WebSocketUser(request.Context())
	if !ok || h == nil || h.Service == nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	instanceID := vmlabConsoleInstanceID(request.URL.Path)
	if instanceID == "" {
		writeAPIError(writer, http.StatusNotFound, "virtual machine console was not found")
		return
	}
	if !sameVMLabConsoleOrigin(request) {
		audit.RecordBestEffort(request.Context(), h.Audit, audit.Event{UserID: user.ID, Role: user.Role, Action: "vmlab.console.session.open", Target: instanceID, Outcome: "failed", Message: "cross-origin VM console request rejected"})
		writeAPIError(writer, http.StatusForbidden, "VM console origin is not allowed")
		return
	}
	if !h.Sessions.acquire(instanceID) {
		writeAPIError(writer, http.StatusTooManyRequests, "VM console session capacity is full")
		return
	}
	defer h.Sessions.release(instanceID)
	stream, instance, err := h.Service.OpenConsole(request.Context(), user, instanceID)
	if err != nil {
		status := http.StatusBadGateway
		message := "virtual machine serial console could not be opened"
		switch {
		case errors.Is(err, hosts.ErrDenied):
			status, message = http.StatusForbidden, "access to this virtual machine is denied"
		case errors.Is(err, vmlab.ErrNotFound):
			status, message = http.StatusNotFound, "virtual machine console was not found"
		case errors.Is(err, vmlab.ErrConflict):
			status, message = http.StatusConflict, "virtual machine is not running"
		case errors.Is(err, vmlab.ErrUnavailable), errors.Is(err, vmlab.ErrExecutorUnavailable):
			status, message = http.StatusServiceUnavailable, "virtual machine console is unavailable"
		}
		writeAPIError(writer, status, message)
		return
	}
	defer stream.Close()
	upgrader := websocket.Upgrader{ReadBufferSize: 4096, WriteBufferSize: 4096, CheckOrigin: sameVMLabConsoleOrigin}
	ws, err := upgrader.Upgrade(writer, request, nil)
	if err != nil {
		audit.RecordBestEffort(request.Context(), h.Audit, audit.Event{UserID: user.ID, Role: user.Role, Action: "vmlab.console.session.open", Target: instance.ID, HostID: instance.HostID, Outcome: "failed", Message: "browser WebSocket upgrade failed"})
		return
	}
	defer ws.Close()
	audit.RecordBestEffort(request.Context(), h.Audit, audit.Event{UserID: user.ID, Role: user.Role, Action: "vmlab.console.session.open", Target: instance.ID, HostID: instance.HostID, Outcome: "success", Message: "VM serial console session opened"})
	defer audit.RecordBestEffort(context.Background(), h.Audit, audit.Event{UserID: user.ID, Role: user.Role, Action: "vmlab.console.session.close", Target: instance.ID, HostID: instance.HostID, Outcome: "success", Message: "VM serial console session closed"})

	ws.SetReadLimit(64 << 10)
	_ = ws.SetReadDeadline(time.Now().Add(75 * time.Second))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(75 * time.Second)) })
	stopHeartbeat := make(chan struct{})
	defer close(stopHeartbeat)
	go func() {
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stopHeartbeat:
				return
			case <-ticker.C:
				if ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(10*time.Second)) != nil {
					return
				}
			}
		}
	}()
	outputDone := make(chan struct{})
	go func() {
		defer close(outputDone)
		buffer := make([]byte, 16<<10)
		for {
			n, readErr := stream.Read(buffer)
			if n > 0 {
				_ = ws.SetWriteDeadline(time.Now().Add(15 * time.Second))
				if ws.WriteMessage(websocket.BinaryMessage, buffer[:n]) != nil {
					return
				}
			}
			if readErr != nil {
				return
			}
		}
	}()
	defer func() { _ = stream.Close(); _ = ws.Close(); <-outputDone }()
	for {
		kind, data, readErr := ws.ReadMessage()
		if readErr != nil {
			return
		}
		_ = ws.SetReadDeadline(time.Now().Add(75 * time.Second))
		if kind != websocket.TextMessage && kind != websocket.BinaryMessage {
			return
		}
		if len(data) == 0 {
			continue
		}
		if _, err := stream.Write(data); err != nil {
			return
		}
	}
}

func vmlabConsoleInstanceID(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) != 6 || parts[0] != "ws" || parts[1] != "v8" || parts[2] != "vmlab" || parts[3] != "instances" || parts[5] != "console" {
		return ""
	}
	return parts[4]
}

func sameVMLabConsoleOrigin(request *http.Request) bool {
	origin := strings.TrimSpace(request.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	return err == nil && parsed.Host != "" && strings.EqualFold(parsed.Host, request.Host) && (parsed.Scheme == "http" || parsed.Scheme == "https")
}
