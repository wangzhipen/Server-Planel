package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
)

// agentOfflineMessage is what pages show while a host's Agent is away: it
// reconnects on its own, so the page says so instead of "unavailable".
const agentOfflineMessage = "host agent is offline; the page works again once it reconnects"

func agentOffline(err error) bool {
	return errors.Is(err, agentsession.ErrOffline) || errors.Is(err, agenttunnel.ErrOffline) || errors.Is(err, agenttunnel.ErrSession)
}

func nonEmptyParam(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// requestGone answers 499 when the browser already gave up on the request
// (O-02): the error is the cancellation, not the panel failing.
func requestGone(c *gin.Context) bool {
	if errors.Is(c.Request.Context().Err(), context.Canceled) {
		c.Status(499)
		return true
	}
	return false
}

// writeAgentOffline is the one answer every host page gives while the
// host's Agent is away (B2-03).
func writeAgentOffline(c *gin.Context) {
	c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "code": "AGENT_OFFLINE", "message": agentOfflineMessage})
}

// attachCause keeps err with the request so the request log can say why a
// 500 happened; the answer itself stays a plain sentence (O-03).
func attachCause(c *gin.Context, err error) {
	if err != nil {
		_ = c.Error(err)
	}
}
