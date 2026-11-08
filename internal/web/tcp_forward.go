package web

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/portmap"
	"github.com/gorilla/websocket"
)

// tcpForwardHandler carries one TCP connection from the Windows client to a
// port on, or reachable from, a managed host: the client listens on a local
// port and opens one of these per connection, so local tools such as a
// database client reach a service the host does not expose. The guard has
// admitted the user to the host; forwarding is for administrators, the same
// as the panel's own port mappings, and the target policy is the same too.
type tcpForwardHandler struct {
	server *Server
}

const tcpForwardChunk = 32 << 10

// forwardTarget is "ip:port" for a target host (empty: the host itself) and
// port, or why it is refused.
func forwardTarget(target, port string) (string, bool, string) {
	number, err := strconv.Atoi(strings.TrimSpace(port))
	if err != nil || number < 1 || number > 65535 {
		return "", false, "port must be between 1 and 65535"
	}
	address, lan, err := portmap.ClassifyTarget(target)
	if err != nil {
		return "", false, "target must be the host itself or a private-network address"
	}
	return net.JoinHostPort(address, strconv.Itoa(number)), lan, ""
}

func (h *tcpForwardHandler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	user, ok := v8WebSocketUser(request.Context())
	if !ok {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	if user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "port forwarding is for administrators")
		return
	}
	services := h.server.services
	if services.PortMap == nil || services.PortMap.Dial == nil || services.Hosts == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "port forwarding transport unavailable")
		return
	}
	query := request.URL.Query()
	target, lan, problem := forwardTarget(query.Get("target"), query.Get("port"))
	if problem != "" {
		writeAPIError(writer, http.StatusBadRequest, problem)
		return
	}
	host, err := services.Hosts.AuthorizeHost(user, query.Get("hostId"))
	if err != nil {
		writeAPIError(writer, http.StatusForbidden, "host access denied")
		return
	}
	dialCtx, cancel := context.WithTimeout(request.Context(), 20*time.Second)
	conn, err := services.PortMap.Dial(dialCtx, hosts.User{ID: user.ID, Role: user.Role}, host, target, lan)
	cancel()
	upgrader := websocket.Upgrader{ReadBufferSize: tcpForwardChunk, WriteBufferSize: tcpForwardChunk, CheckOrigin: sameVMLabConsoleOrigin}
	ws, upgradeErr := upgrader.Upgrade(writer, request, nil)
	if upgradeErr != nil {
		if conn != nil {
			_ = conn.Close()
		}
		return
	}
	defer ws.Close()
	if err != nil {
		// A failed upgrade body is unreadable to the client, so the reason
		// travels as the first text frame.
		_ = ws.WriteJSON(map[string]any{"type": "error", "message": "could not reach " + target + " from the host: " + truncateForwardError(err)})
		return
	}
	defer conn.Close()
	_ = ws.WriteJSON(map[string]any{"type": "ready", "target": target})
	ws.SetReadLimit(4 << 20)
	relayTCPForward(ws, conn)
}

func truncateForwardError(err error) string {
	text := err.Error()
	if len(text) > 200 {
		text = text[:200]
	}
	return text
}

// relayTCPForward copies binary frames to the connection and the connection's
// bytes back as binary frames until either side ends.
func relayTCPForward(ws *websocket.Conn, conn net.Conn) {
	var once sync.Once
	stop := func() {
		once.Do(func() {
			_ = conn.Close()
			_ = ws.Close()
		})
	}
	var writeMu sync.Mutex
	go func() {
		defer stop()
		buffer := make([]byte, tcpForwardChunk)
		for {
			count, err := conn.Read(buffer)
			if count > 0 {
				writeMu.Lock()
				_ = ws.SetWriteDeadline(time.Now().Add(30 * time.Second))
				writeErr := ws.WriteMessage(websocket.BinaryMessage, buffer[:count])
				writeMu.Unlock()
				if writeErr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	defer stop()
	for {
		kind, data, err := ws.ReadMessage()
		if err != nil {
			return
		}
		if kind != websocket.BinaryMessage {
			continue
		}
		if _, err := conn.Write(data); err != nil {
			return
		}
	}
}
