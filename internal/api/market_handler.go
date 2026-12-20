package api

import (
	"errors"
	"net/http"
	"strings"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/market"
	"github.com/dapenginfo/server-panel-v4/internal/marketrun"
	"github.com/dapenginfo/server-panel-v4/internal/software"
	"github.com/gin-gonic/gin"
)

type MarketHandler struct{ service *marketrun.Service }

func NewMarketHandler(service *marketrun.Service) *MarketHandler {
	return &MarketHandler{service: service}
}

func RegisterMarketRoutes(group *gin.RouterGroup, handler *MarketHandler) {
	group.GET(generated.GinPath("market.catalog"), handler.Catalog)
	group.GET(generated.GinPath("market.sources"), handler.Sources)
	group.GET(generated.GinPath("market.check"), handler.Check)
	group.GET(generated.GinPath("market.installed"), handler.Installed)
	group.POST(generated.GinPath("market.install"), handler.Install)
	group.POST(generated.GinPath("market.uninstall"), handler.Uninstall)
}

func (h *MarketHandler) ready(c *gin.Context) bool {
	if h == nil || h.service == nil || h.service.Catalog == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "software market unavailable"})
		return false
	}
	return true
}

func (h *MarketHandler) Catalog(c *gin.Context) {
	if _, ok := actorFromContext(c); !ok || !h.ready(c) {
		return
	}
	state := h.service.Catalog.Catalog(c.Query("refresh") == "1")
	c.JSON(http.StatusOK, gin.H{"success": true, "categories": market.Categories, "dockerGroups": market.DockerGroups, "apps": state.Entries, "updatedAt": state.Updated, "refreshing": state.Refreshing, "discoveryFailures": state.Failures})
}

func (h *MarketHandler) Sources(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !h.ready(c) {
		return
	}
	report := h.service.CheckSources(c.Request.Context(), actor, c.Query("hostId"), c.Query("refresh") == "1")
	c.JSON(http.StatusOK, gin.H{
		"success":   true,
		"sources":   report.Sources,
		"summary":   report.Summary,
		"checkedAt": report.CheckedAt,
		"hostId":    report.HostID,
	})
}

func (h *MarketHandler) Check(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !h.ready(c) {
		return
	}
	check, err := h.service.Check(c.Request.Context(), actor, c.Param("hostId"), c.Query("refresh") == "1")
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "check": check})
}

func (h *MarketHandler) Installed(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !h.ready(c) {
		return
	}
	items, err := h.service.Installed(c.Request.Context(), actor, c.Param("hostId"))
	if err != nil {
		writeServiceError(c, err)
		return
	}
	if items == nil {
		items = []marketrun.Installed{}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "installed": items})
}

func (h *MarketHandler) Install(c *gin.Context)   { h.action(c, "install") }
func (h *MarketHandler) Uninstall(c *gin.Context) { h.action(c, "uninstall") }

func (h *MarketHandler) action(c *gin.Context, operation string) {
	actor, ok := actorFromContext(c)
	if !ok || !h.ready(c) {
		return
	}
	var input generated.V8MarketActionInput
	if err := c.ShouldBindJSON(&input); err != nil || strings.TrimSpace(input.AppId) == "" || strings.TrimSpace(input.Version) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "appId and version are required"})
		return
	}
	if !input.Confirm {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "confirmation required"})
		return
	}
	if operation == "uninstall" && input.Purge {
		operation = "purge"
	}
	task, err := h.service.Start(c.Request.Context(), actor, c.Param("hostId"), operation, strings.TrimSpace(input.AppId), strings.TrimSpace(input.Version))
	var blocked *marketrun.BlockedError
	switch {
	case err == nil:
		c.JSON(http.StatusAccepted, gin.H{"success": true, "task": task})
	case errors.As(err, &blocked):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "the host does not meet the requirements", "reasons": blocked.Reasons})
	case errors.Is(err, hosts.ErrDenied):
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
	case errors.Is(err, software.ErrUnsupportedSoftware), errors.Is(err, software.ErrInvalidVersion), errors.Is(err, software.ErrInvalidTask):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "unknown app or version"})
	case errors.Is(err, software.ErrUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": err.Error()})
	default:
		if task.ID != "" {
			c.JSON(http.StatusAccepted, gin.H{"success": true, "task": task, "message": err.Error()})
			return
		}
		writeServiceError(c, err)
	}
}
