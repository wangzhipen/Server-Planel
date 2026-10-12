package api

import (
	"net/http"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

type SessionHandler struct{}

func NewSessionHandler() *SessionHandler { return &SessionHandler{} }

func RegisterSessionRoutes(group *gin.RouterGroup, handler *SessionHandler) {
	group.GET(generated.GinPath("session.current"), handler.Current)
}

func (h *SessionHandler) Current(c *gin.Context) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"user": gin.H{
			"id":       principal.ID,
			"username": principal.Username,
			"role":     principal.Role,
			// restricted is "password" or "mfa" until the account completes
			// the required step; the UI then shows only that step.
			"restricted": principal.Restricted,
		},
	})
}
