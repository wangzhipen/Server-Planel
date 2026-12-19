package agenttunnel

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/gorilla/websocket"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
)

// DesktopPathHandler exposes only an opaque, owner-bound session id. It
// translates that id into the existing purpose-bound Agent tunnel so browser
// clients never receive credentials or loopback targets.
type DesktopPathHandler struct {
	Browser *BrowserHandler
	Auth    *auth.Service
	Desktop interface {
		Get(string, string) (remote.Session, error)
	}
	// Direct dials the loopback VNC port of a Direct SSH host.
	Direct func(ctx context.Context, user hosts.User, hostID string, port int) (net.Conn, error)
	// RDP renders RDP sessions in the browser through guacd.
	RDP *RDPBridge
}

func (h *DesktopPathHandler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	if h == nil || h.Browser == nil || h.Auth == nil || h.Desktop == nil {
		http.Error(writer, "desktop gateway unavailable", http.StatusServiceUnavailable)
		return
	}
	prefix := "/ws/v8/desktop/"
	if !strings.HasPrefix(request.URL.Path, prefix) {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	sessionID := strings.TrimPrefix(request.URL.Path, prefix)
	if sessionID == "" || strings.ContainsAny(sessionID, "/\r\n") {
		writer.WriteHeader(http.StatusBadRequest)
		return
	}
	cookie, err := request.Cookie(browserSessionCookie)
	if err != nil {
		http.Error(writer, "authentication required", http.StatusUnauthorized)
		return
	}
	user, err := h.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		http.Error(writer, "authentication required", http.StatusUnauthorized)
		return
	}
	session, err := h.Desktop.Get(user.ID, sessionID)
	if err != nil {
		http.Error(writer, "desktop session unavailable", http.StatusNotFound)
		return
	}
	if session.Protocol == remote.ProtocolRDP && wantsGuacamole(request) {
		h.RDP.serve(writer, request, hosts.User{ID: user.ID, Role: user.Role}, user.Username, session)
		return
	}
	if session.Transport == "direct" {
		h.serveDirect(writer, request, hosts.User{ID: user.ID, Role: user.Role}, session)
		return
	}
	query := request.URL.Query()
	query.Set("hostId", session.HostID)
	query.Set("purpose", string(session.Protocol))
	query.Set("desktopSessionId", session.ID)
	clone := request.Clone(request.Context())
	clone.URL = &url.URL{Path: "/ws/v8/agent", RawQuery: query.Encode()}
	h.Browser.ServeHTTP(writer, clone)
}

// serveDirect relays the noVNC WebSocket (binary RFB frames) to the host's
// loopback VNC server through the host's SSH connection.
func (h *DesktopPathHandler) serveDirect(writer http.ResponseWriter, request *http.Request, user hosts.User, session remote.Session) {
	if h.Direct == nil {
		http.Error(writer, "direct desktop unavailable", http.StatusServiceUnavailable)
		return
	}
	_, portText, err := net.SplitHostPort(session.Target)
	port, _ := strconv.Atoi(portText)
	if err != nil || port == 0 {
		http.Error(writer, "desktop session unavailable", http.StatusNotFound)
		return
	}
	dialCtx, cancel := context.WithTimeout(request.Context(), 20*time.Second)
	conn, err := h.Direct(dialCtx, user, session.HostID, port)
	cancel()
	if err != nil {
		http.Error(writer, "desktop target unreachable", http.StatusBadGateway)
		return
	}
	defer conn.Close()
	upgrader := websocket.Upgrader{ReadBufferSize: 64 << 10, WriteBufferSize: 64 << 10, CheckOrigin: browserOrigin, Subprotocols: []string{"binary"}}
	socket, err := upgrader.Upgrade(writer, request, nil)
	if err != nil {
		return
	}
	defer socket.Close()
	socket.SetReadLimit(4 << 20)
	var once, activated sync.Once
	var writeMu sync.Mutex
	done := make(chan struct{})
	stop := func() { once.Do(func() { close(done); _ = conn.Close(); _ = socket.Close() }) }
	go func() {
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				writeMu.Lock()
				_ = socket.SetWriteDeadline(time.Now().Add(10 * time.Second))
				err := socket.WriteMessage(websocket.PingMessage, nil)
				writeMu.Unlock()
				if err != nil {
					stop()
					return
				}
			}
		}
	}()
	go func() {
		defer stop()
		buffer := make([]byte, 64<<10)
		for {
			n, readErr := conn.Read(buffer)
			if n > 0 {
				writeMu.Lock()
				_ = socket.SetWriteDeadline(time.Now().Add(30 * time.Second))
				writeErr := socket.WriteMessage(websocket.BinaryMessage, buffer[:n])
				writeMu.Unlock()
				if writeErr != nil {
					return
				}
				activated.Do(func() { activateDesktopStream(h.Desktop, user.ID, session.ID) })
			}
			if readErr != nil {
				if readErr != io.EOF {
					writeMu.Lock()
					_ = socket.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseGoingAway, "desktop closed"), time.Now().Add(time.Second))
					writeMu.Unlock()
				}
				return
			}
		}
	}()
	go func() {
		defer stop()
		_ = socket.SetReadDeadline(time.Now().Add(90 * time.Second))
		socket.SetPongHandler(func(string) error {
			return socket.SetReadDeadline(time.Now().Add(90 * time.Second))
		})
		for {
			_ = socket.SetReadDeadline(time.Now().Add(90 * time.Second))
			kind, data, readErr := socket.ReadMessage()
			if readErr != nil {
				return
			}
			if kind != websocket.BinaryMessage && kind != websocket.TextMessage {
				continue
			}
			if _, writeErr := conn.Write(data); writeErr != nil {
				return
			}
		}
	}()
	<-done
}
