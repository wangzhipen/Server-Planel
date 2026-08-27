package api

import (
	"errors"
	"net/http"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	dashboardservice "github.com/dapenginfo/server-panel-v4/internal/service/dashboard"
	"github.com/gin-gonic/gin"
)

type DashboardHandler struct {
	service *dashboardservice.Service
}

func NewDashboardHandler(service *dashboardservice.Service) *DashboardHandler {
	return &DashboardHandler{service: service}
}

func RegisterDashboardRoutes(group *gin.RouterGroup, handler *DashboardHandler) {
	group.GET(generated.GinPath("dashboard.operations"), handler.Operations)
}

func (h *DashboardHandler) Operations(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "dashboard service unavailable"})
		return
	}
	snapshot, err := h.service.Operations(c.Request.Context(), actor)
	if err != nil {
		if errors.Is(err, hosts.ErrDenied) {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "dashboard access denied"})
			return
		}
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "dashboard service unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success":      true,
		"dashboard":    snapshot,
		"health":       snapshot.Health,
		"risks":        snapshot.Health.Risks,
		"aiSuggestion": snapshot.Health.AISuggestion,
	})
}
