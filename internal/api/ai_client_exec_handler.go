package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
)

// ClientExec is the Windows client's channel for the assistant (DA0): the
// client keeps it open while the person is signed in, and runs the
// operations the assistant's runs send to this computer. Only a browser
// session (the client's sign-in) may open it, never an API token.
func (h *AIHandler) ClientExec(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if strings.TrimSpace(c.GetHeader("Authorization")) != "" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "the client channel needs a signed-in session"})
		return
	}
	hub, err := h.service.Clients()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "AI is unavailable"})
		return
	}
	upgrader := websocket.Upgrader{ReadBufferSize: 64 << 10, WriteBufferSize: 64 << 10, CheckOrigin: sameOriginRequest}
	conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	// A frame is at most 4 MB; bigger results come in chunks.
	conn.SetReadLimit(4 << 20)
	_ = hub.Serve(c.Request.Context(), actor.ID, &idleConn{conn: conn})
}

// ClientDevices lists the caller's connected clients.
func (h *AIHandler) ClientDevices(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	devices, err := h.service.ClientDevices(actor)
	if err != nil {
		devices = []core.ClientDevice{}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "devices": devices})
}

// idleConn drops a client that has said nothing (not even a pong) for
// ClientExecIdle, and bounds each write.
type idleConn struct{ conn *websocket.Conn }

func (c *idleConn) ReadJSON(value any) error {
	_ = c.conn.SetReadDeadline(time.Now().Add(core.ClientExecIdle))
	return c.conn.ReadJSON(value)
}

func (c *idleConn) WriteJSON(value any) error {
	_ = c.conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
	return c.conn.WriteJSON(value)
}

func (c *idleConn) Close() error { return c.conn.Close() }

// sameOriginRequest admits a WebSocket from the panel's own pages (and the
// client, which sends the panel's origin).
func sameOriginRequest(request *http.Request) bool {
	origin := strings.TrimSpace(request.Header.Get("Origin"))
	if origin == "" || strings.EqualFold(origin, "null") {
		return false
	}
	parsed, err := http.NewRequest(http.MethodGet, origin, nil)
	if err != nil {
		return false
	}
	return (parsed.URL.Scheme == "http" || parsed.URL.Scheme == "https") && parsed.URL.Host == request.Host
}
