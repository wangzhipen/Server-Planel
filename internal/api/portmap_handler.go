package api

import (
	"errors"
	"fmt"
	"net/http"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/portmap"
	"github.com/gin-gonic/gin"
)

type PortMapHandler struct {
	service       *portmap.Service
	audit         *audit.Service
	clientAddress func(*http.Request) string
}

func NewPortMapHandler(service *portmap.Service, auditService *audit.Service, clientAddress func(*http.Request) string) *PortMapHandler {
	return &PortMapHandler{service: service, audit: auditService, clientAddress: clientAddress}
}

func (h *PortMapHandler) record(c *gin.Context, actor hosts.User, action, hostID, target, message string) {
	audit.RecordBestEffort(c.Request.Context(), h.audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: action, HostID: hostID, Target: target, Outcome: "success", Message: message})
}

func RegisterPortMapRoutes(group *gin.RouterGroup, handler *PortMapHandler) {
	group.GET(generated.GinPath("portmap.list"), handler.List)
	group.POST(generated.GinPath("portmap.create"), handler.Create)
	group.PATCH(generated.GinPath("portmap.update"), handler.Update)
	group.DELETE(generated.GinPath("portmap.delete"), handler.Delete)
	group.POST(generated.GinPath("portmap.test"), handler.Test)
	group.GET(generated.GinPath("portmap.events"), handler.Events)
	group.POST(generated.GinPath("portmap.disable_all"), handler.DisableAll)
}

func (h *PortMapHandler) actor(c *gin.Context) (hosts.User, bool) {
	actor, ok := actorFromContext(c)
	if !ok {
		return hosts.User{}, false
	}
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "port forwarding unavailable"})
		return hosts.User{}, false
	}
	return actor, true
}

func writePortMapError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, portmap.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, portmap.ErrPortInUse), errors.Is(err, portmap.ErrDomainInUse):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, portmap.ErrInvalid), errors.Is(err, portmap.ErrPortRange), errors.Is(err, portmap.ErrTargetDenied):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	default:
		writeServiceError(c, err)
	}
}

func (h *PortMapHandler) List(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	client := c.ClientIP()
	if h.clientAddress != nil {
		client = h.clientAddress(c.Request)
	}
	low, high := h.service.PortRange()
	c.JSON(http.StatusOK, gin.H{"success": true, "mappings": h.service.List(actor), "clientAddress": client, "listenHost": h.service.BindHost, "portRange": gin.H{"min": low, "max": high}})
}

func (h *PortMapHandler) Create(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input portmap.Input
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	status, err := h.service.Create(actor, input)
	if err != nil {
		writePortMapError(c, err)
		return
	}
	h.record(c, actor, "portmap.create", status.HostID, status.ID, fmt.Sprintf("%s → %s:%d/%s on :%d", status.Name, status.TargetHost, status.TargetPort, status.Protocol, status.ListenPort))
	c.JSON(http.StatusCreated, gin.H{"success": true, "mapping": status})
}

func (h *PortMapHandler) Update(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input portmap.UpdateInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid update request"})
		return
	}
	status, err := h.service.Update(actor, c.Param("mappingId"), input)
	if err != nil {
		writePortMapError(c, err)
		return
	}
	summary := "updated"
	if input.Enabled != nil {
		summary = map[bool]string{true: "enabled", false: "disabled"}[*input.Enabled]
	}
	h.record(c, actor, "portmap.update", status.HostID, status.ID, summary)
	c.JSON(http.StatusOK, gin.H{"success": true, "mapping": status})
}

func (h *PortMapHandler) Events(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	events, err := h.service.Events(actor, c.Param("mappingId"))
	if err != nil {
		writePortMapError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "events": events})
}

func (h *PortMapHandler) DisableAll(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	disabled, err := h.service.DisableAll(actor)
	if err != nil {
		writePortMapError(c, err)
		return
	}
	h.record(c, actor, "portmap.disable_all", "", "*", fmt.Sprintf("disabled %d mappings", disabled))
	c.JSON(http.StatusOK, gin.H{"success": true, "disabled": disabled})
}

func (h *PortMapHandler) Delete(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	if err := h.service.Delete(actor, c.Param("mappingId")); err != nil {
		writePortMapError(c, err)
		return
	}
	h.record(c, actor, "portmap.delete", "", c.Param("mappingId"), "deleted")
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *PortMapHandler) Test(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	result, err := h.service.Test(c.Request.Context(), actor, c.Param("mappingId"))
	if err != nil {
		writePortMapError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}
