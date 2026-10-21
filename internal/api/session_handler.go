package api

import (
	"context"
	"net/http"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

type SessionHandler struct {
	// Theme returns the panel's default theme, so every page follows an
	// administrator's choice without a reload of the sign-in page.
	Theme func(context.Context) string
}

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
	theme := ""
	if h.Theme != nil {
		theme = h.Theme(c.Request.Context())
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"panel":   gin.H{"theme": theme},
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
