// Package api contains thin V8 HTTP handlers. It maps transport data to the
// HostService interface and does not own authorization or persistence logic.
package api

import (
	"errors"
	"net/http"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	hostservice "github.com/dapenginfo/server-panel-v4/internal/service/host"
	"github.com/gin-gonic/gin"
)

type HostHandler struct {
	service *hostservice.HostService
}

func NewHostHandler(service *hostservice.HostService) *HostHandler {
	return &HostHandler{service: service}
}

func RegisterHostRoutes(group *gin.RouterGroup, handler *HostHandler) {
	group.GET(generated.GinPath("hosts.list"), handler.List)
	group.GET(generated.GinPath("hosts.detail"), handler.Get)
}

func (h *HostHandler) List(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	items, err := h.service.List(c.Request.Context(), actor)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "hosts": mapHosts(items)})
}

func (h *HostHandler) Get(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	item, err := h.service.Get(c.Request.Context(), actor, c.Param("hostId"))
	if err != nil {
		writeServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "host": mapHost(item)})
}

func actorFromContext(c *gin.Context) (hosts.User, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return hosts.User{}, false
	}
	return hosts.User{ID: principal.ID, Role: principal.Role}, true
}

func writeServiceError(c *gin.Context, err error) {
	if errors.Is(err, hosts.ErrDenied) {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "host service unavailable"})
}

func mapHosts(items []hosts.Host) []generated.V8Host {
	result := make([]generated.V8Host, 0, len(items))
	for _, item := range items {
		result = append(result, mapHost(item))
	}
	return result
}

func mapHost(item hosts.Host) generated.V8Host {
	return generated.V8Host{ID: item.ID, Name: item.Name, Address: item.Address, ConnectionMode: item.ConnectionMode, OS: item.OS, Environment: item.Environment, MonitorType: item.MonitorType, SSHPort: item.SSHPort, RDPPort: item.RDPPort, Enabled: item.Enabled}
}
