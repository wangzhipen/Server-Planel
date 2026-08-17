package agenttunnel

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/gorilla/websocket"
)

const browserSessionCookie = "panel_v4_session"

// BrowserHandler bridges an authenticated browser to a single purpose-bound
// Agent channel. It does not expose arbitrary Agent TCP forwarding.
type BrowserHandler struct {
	Auth     *auth.Service
	Sessions *agentsession.Manager
	Tunnel   *Manager
	Agents   interface {
		ByHost(context.Context, string) (agent.Record, error)
	}
}

func (h *BrowserHandler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet || h == nil || h.Auth == nil || h.Sessions == nil || h.Tunnel == nil {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	cookie, err := request.Cookie(browserSessionCookie)
	if err != nil {
		http.Error(writer, "authentication is required", http.StatusUnauthorized)
		return
	}
	user, err := h.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		http.Error(writer, "authentication is required", http.StatusUnauthorized)
		return
	}
	hostID := request.URL.Query().Get("hostId")
	purpose := agentsession.Purpose(request.URL.Query().Get("purpose"))
	if purpose == agentsession.Software {
		http.Error(writer, "software sessions are service-owned", http.StatusBadRequest)
		return
	}
	session, err := h.Sessions.Open(request.Context(), hosts.User{ID: user.ID, Role: user.Role}, hostID, purpose)
	if err != nil {
		http.Error(writer, browserError(err), browserStatus(err))
		return
	}
	defer h.Sessions.Close(session.ID)
	if purpose == agentsession.RDP || purpose == agentsession.VNC {
		if h.Agents == nil {
			http.Error(writer, "desktop capability unavailable", http.StatusServiceUnavailable)
			return
		}
		record, readErr := h.Agents.ByHost(request.Context(), hostID)
		if readErr != nil || record.Status != "online" || !desktopPurposeAvailable(record.Identity.RemoteDesktop, purpose) {
			http.Error(writer, "desktop protocol unavailable", http.StatusConflict)
			return
		}
	}
	channel, err := h.Tunnel.Open(session)
	if err != nil {
		http.Error(writer, "agent tunnel is unavailable", http.StatusServiceUnavailable)
		return
	}
	defer h.Tunnel.Close(session.ID)
	upgrader := websocket.Upgrader{ReadBufferSize: 4096, WriteBufferSize: 4096, CheckOrigin: browserOrigin}
	ws, err := upgrader.Upgrade(writer, request, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	ws.SetReadLimit(64 * 1024)
	_ = ws.SetReadDeadline(time.Now().Add(90 * time.Second))
	var writeMu sync.Mutex
	write := func(value any) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = ws.SetWriteDeadline(time.Now().Add(15 * time.Second))
		return ws.WriteJSON(value)
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			frame, readErr := channel.Receive(request.Context())
			if readErr != nil {
				return
			}
			if frame.Purpose == string(agentsession.RDP) || frame.Purpose == string(agentsession.VNC) {
				if frame.Type == "data" {
					if writeBinary(ws, &writeMu, frame.Binary) != nil {
						return
					}
					continue
				}
			}
			if write(frame) != nil {
				return
			}
		}
	}()
	for {
		messageType, body, readErr := ws.ReadMessage()
		if readErr != nil {
			return
		}
		_ = ws.SetReadDeadline(time.Now().Add(90 * time.Second))
		if messageType == websocket.BinaryMessage && (session.Purpose == agentsession.RDP || session.Purpose == agentsession.VNC) {
			if err := channel.Send(protocol.TunnelFrame{Type: "data", SessionID: session.ID, Purpose: string(session.Purpose), Binary: append([]byte(nil), body...)}); err != nil {
				return
			}
			continue
		}
		var message struct {
			Type    string          `json:"type"`
			Data    string          `json:"data"`
			Request json.RawMessage `json:"request"`
		}
		if json.Unmarshal(body, &message) != nil {
			continue
		}
		switch message.Type {
		case "desktop":
			if session.Purpose != agentsession.RDP && session.Purpose != agentsession.VNC {
				return
			}
			payload, decodeErr := base64.StdEncoding.DecodeString(message.Data)
			if decodeErr != nil {
				return
			}
			if err := channel.Send(protocol.TunnelFrame{Type: "data", SessionID: session.ID, Purpose: string(session.Purpose), Binary: payload}); err != nil {
				return
			}
		case "input":
			if err := channel.Send(protocol.TunnelFrame{Type: "input", SessionID: session.ID, Payload: MarshalPayload(message.Data)}); err != nil {
				return
			}
		case "file":
			if (session.Purpose != agentsession.File && session.Purpose != agentsession.Transfer) || len(message.Request) == 0 {
				return
			}
			if err := channel.Send(protocol.TunnelFrame{Type: "data", SessionID: session.ID, Payload: message.Request}); err != nil {
				return
			}
		case "operation":
			if session.Purpose != agentsession.Operations || len(message.Request) == 0 {
				return
			}
			if err := channel.Send(protocol.TunnelFrame{Type: "data", SessionID: session.ID, Purpose: string(session.Purpose), Payload: message.Request}); err != nil {
				return
			}
		case "ping":
			if write(map[string]string{"type": "pong"}) != nil {
				return
			}
		case "close":
			return
		}
	}
}

func desktopPurposeAvailable(value protocol.RemoteDesktop, purpose agentsession.Purpose) bool {
	for _, item := range value.AvailableProtocols {
		if item == string(purpose) && value.Supported {
			return true
		}
	}
	return false
}

func writeBinary(ws *websocket.Conn, mu *sync.Mutex, payload []byte) error {
	mu.Lock()
	defer mu.Unlock()
	_ = ws.SetWriteDeadline(time.Now().Add(15 * time.Second))
	return ws.WriteMessage(websocket.BinaryMessage, payload)
}

func browserOrigin(request *http.Request) bool {
	origin := request.Header.Get("Origin")
	if origin == "" {
		return true
	}
	value, err := http.NewRequest(http.MethodGet, origin, nil)
	return err == nil && value.URL.Host == request.Host
}
func browserStatus(err error) int {
	if errors.Is(err, agentsession.ErrDenied) {
		return http.StatusForbidden
	}
	if errors.Is(err, agentsession.ErrOffline) {
		return http.StatusServiceUnavailable
	}
	return http.StatusBadRequest
}
func browserError(err error) string {
	if errors.Is(err, agentsession.ErrOffline) {
		return "agent is offline"
	}
	return "agent session is unavailable"
}
