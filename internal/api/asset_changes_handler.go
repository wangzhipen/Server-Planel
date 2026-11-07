package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/inventory"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// AssetChangesHandler serves what changed on a host's hardware, system,
// disks, network configuration and installed software, newest first.
type AssetChangesHandler struct {
	Inventory *inventory.Service
	Hosts     interface {
		AuthorizeHost(hosts.User, string) (hosts.Host, error)
	}
}

func RegisterAssetChangeRoutes(group *gin.RouterGroup, handler *AssetChangesHandler) {
	group.GET(generated.GinPath("hosts.asset-changes"), handler.List)
}

func (h *AssetChangesHandler) List(c *gin.Context) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return
	}
	if h == nil || h.Inventory == nil || h.Hosts == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "asset history is unavailable"})
		return
	}
	hostID := c.Param("hostId")
	if _, err := h.Hosts.AuthorizeHost(hosts.User{ID: principal.ID, Role: principal.Role}, hostID); err != nil {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	changes, err := h.Inventory.Changes(c.Request.Context(), hostID, limit)
	if errors.Is(err, inventory.ErrNoChangeLog) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "could not read the asset history"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "hostId": hostID, "changes": changes})
}
