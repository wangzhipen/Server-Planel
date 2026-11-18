package api

import (
	"errors"
	"net/http"
	"strings"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/recovery"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/dapenginfo/server-panel-v4/internal/trial"
	"github.com/gin-gonic/gin"
)

// RecoveryHandler serves the unified recycle bin (log-audit design LA7).
type RecoveryHandler struct {
	Recovery *recovery.Service
}

func RegisterRecoveryRoutes(group *gin.RouterGroup, handler *RecoveryHandler) {
	group.GET(generated.GinPath("recovery.points"), handler.List)
	group.GET(generated.GinPath("recovery.preview"), handler.Preview)
	group.POST(generated.GinPath("recovery.restore"), handler.Restore)
	group.DELETE(generated.GinPath("recovery.purge"), handler.Purge)
}

func (h *RecoveryHandler) ready(c *gin.Context) (hosts.User, string, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return hosts.User{}, "", false
	}
	if h == nil || h.Recovery == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "the recycle bin is unavailable"})
		return hosts.User{}, "", false
	}
	return hosts.User{ID: principal.ID, Role: principal.Role}, principal.Username, true
}

func writeRecoveryError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, recovery.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "the recovery point does not exist"})
	case errors.Is(err, recovery.ErrDenied), errors.Is(err, hosts.ErrDenied):
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "no access to this recovery point"})
	case errors.Is(err, recovery.ErrHeld):
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "legal_hold", "message": err.Error()})
	case errors.Is(err, recovery.ErrGone):
		c.JSON(http.StatusGone, gin.H{"success": false, "code": "recovery_gone", "message": err.Error()})
	case errors.Is(err, recovery.ErrInvalid), errors.Is(err, recovery.ErrUnsupported), errors.Is(err, trial.ErrBusy), errors.Is(err, trial.ErrNotOpen):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, recovery.ErrUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "the recycle bin is unavailable"})
	default:
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
	}
}

// List is ?hostId= (a host's points) or none (panel and cluster points,
// admins only), with an optional ?kind=.
func (h *RecoveryHandler) List(c *gin.Context) {
	user, _, ok := h.ready(c)
	if !ok {
		return
	}
	points, usage, err := h.Recovery.List(c.Request.Context(), user, strings.TrimSpace(c.Query("hostId")), recovery.Kind(strings.TrimSpace(c.Query("kind"))))
	if err != nil {
		writeRecoveryError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "points": points, "usage": usage})
}

func (h *RecoveryHandler) Preview(c *gin.Context) {
	user, username, ok := h.ready(c)
	if !ok {
		return
	}
	preview, err := h.Recovery.Preview(c.Request.Context(), user, username, c.Param("pointId"))
	if err != nil {
		writeRecoveryError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "preview": preview})
}

func (h *RecoveryHandler) Restore(c *gin.Context) {
	user, username, ok := h.ready(c)
	if !ok {
		return
	}
	var input generated.V8RecoveryRestoreInput
	if c.Request.ContentLength != 0 {
		if err := c.ShouldBindJSON(&input); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid restore request"})
			return
		}
	}
	options := recovery.Options{Mode: strings.TrimSpace(input.Mode), Name: strings.TrimSpace(input.Name)}
	point, err := h.Recovery.Restore(c.Request.Context(), user, username, c.Param("pointId"), options)
	if err != nil {
		writeRecoveryError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "point": point})
}

func (h *RecoveryHandler) Purge(c *gin.Context) {
	user, username, ok := h.ready(c)
	if !ok {
		return
	}
	if err := h.Recovery.Purge(c.Request.Context(), user, username, c.Param("pointId")); err != nil {
		writeRecoveryError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
