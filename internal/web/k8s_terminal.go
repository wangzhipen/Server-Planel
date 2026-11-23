package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/gorilla/websocket"
)

// k8sTerminalHandler bridges the browser terminal to a container: exec, or
// attach to an ephemeral debug container (debug=1). Access is decided by
// the K8s service and then by the cluster's RBAC for the user's identity.
type k8sTerminalHandler struct {
	Service *k8s.Service
}

const (
	k8sTerminalIdle = 30 * time.Minute
	k8sTerminalMax  = 4 * time.Hour
)

func (h *k8sTerminalHandler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	user, ok := v8WebSocketUser(request.Context())
	if !ok {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	if h.Service == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "kubernetes module unavailable")
		return
	}
	if !sameVMLabConsoleOrigin(request) {
		writeAPIError(writer, http.StatusForbidden, "origin not allowed")
		return
	}
	query := request.URL.Query()
	clusterID := strings.TrimPrefix(request.URL.Path, "/ws/v8/k8s/clusters/")
	clusterID, _, _ = strings.Cut(clusterID, "/")
	terminal, err := h.Service.OpenTerminal(request.Context(), user, clusterID, k8s.TerminalInput{
		Namespace: query.Get("namespace"), Pod: query.Get("pod"), Container: query.Get("container"),
		Debug: query.Get("debug") == "1", Image: query.Get("image"),
	})
	if err != nil {
		status := http.StatusBadGateway
		switch {
		case errors.Is(err, k8s.ErrDenied):
			status = http.StatusForbidden
		case errors.Is(err, k8s.ErrInvalid), errors.Is(err, k8s.ErrNotFound):
			status = http.StatusBadRequest
		}
		// The browser cannot read a failed upgrade's body, so the reason is
		// sent over an upgraded socket when possible.
		upgrader := websocket.Upgrader{CheckOrigin: sameVMLabConsoleOrigin}
		if ws, upgradeErr := upgrader.Upgrade(writer, request, nil); upgradeErr == nil {
			_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
			_ = ws.WriteJSON(map[string]any{"type": "error", "status": status, "message": err.Error()})
			_ = ws.Close()
			return
		}
		writeAPIError(writer, status, err.Error())
		return
	}
	defer terminal.Close()
	upgrader := websocket.Upgrader{ReadBufferSize: 8192, WriteBufferSize: 32 << 10, CheckOrigin: sameVMLabConsoleOrigin}
	ws, err := upgrader.Upgrade(writer, request, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	ws.SetReadLimit(64 << 10)
	var wsMu sync.Mutex
	writeJSON := func(v any) error {
		wsMu.Lock()
		defer wsMu.Unlock()
		_ = ws.SetWriteDeadline(time.Now().Add(15 * time.Second))
		return ws.WriteJSON(v)
	}
	writeBinary := func(data []byte) error {
		wsMu.Lock()
		defer wsMu.Unlock()
		_ = ws.SetWriteDeadline(time.Now().Add(15 * time.Second))
		return ws.WriteMessage(websocket.BinaryMessage, data)
	}
	_ = writeJSON(map[string]any{"type": "ready", "container": terminal.Container})
	done := make(chan struct{})
	lastInput := time.Now()
	inputs := make(chan struct{}, 1)
	// Container → browser.
	go func() {
		defer close(done)
		for {
			output, finished, message, err := terminal.Read()
			if len(output) > 0 {
				if writeBinary(output) != nil {
					return
				}
			}
			if finished {
				if err != nil && message == "" {
					message = err.Error()
				}
				_ = writeJSON(map[string]any{"type": "exit", "message": message})
				return
			}
		}
	}()
	// Browser → container.
	go func() {
		for {
			_, data, err := ws.ReadMessage()
			if err != nil {
				_ = terminal.Close()
				return
			}
			var message k8s.TerminalMessage
			if json.Unmarshal(data, &message) != nil {
				continue
			}
			switch message.Type {
			case "input":
				select {
				case inputs <- struct{}{}:
				default:
				}
				if terminal.Write([]byte(message.Data)) != nil {
					return
				}
			case "resize":
				_ = terminal.Resize(message.Cols, message.Rows)
			}
		}
	}()
	idle := time.NewTicker(time.Minute)
	defer idle.Stop()
	limit := time.NewTimer(k8sTerminalMax)
	defer limit.Stop()
	for {
		select {
		case <-done:
			return
		case <-inputs:
			lastInput = time.Now()
		case <-idle.C:
			if time.Since(lastInput) > k8sTerminalIdle {
				_ = writeJSON(map[string]any{"type": "exit", "message": "idle for 30 minutes"})
				return
			}
		case <-limit.C:
			_ = writeJSON(map[string]any{"type": "exit", "message": "session time limit reached"})
			return
		}
	}
}
