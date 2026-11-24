package api

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
)

func (h *VMLabHandler) ForceStopInstance(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	instance, err := h.service.ForceStop(c.Request.Context(), actor, c.Param("instanceId"))
	if err != nil {
		writeVMLabError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "instance": instance})
}

func (h *VMLabHandler) SetAutostart(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(io.LimitReader(c.Request.Body, 4<<10)).Decode(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid autostart payload"})
		return
	}
	if err := h.service.SetAutostart(c.Request.Context(), actor, c.Param("instanceId"), body.Enabled); err != nil {
		writeVMLabError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "enabled": body.Enabled})
}

func (h *VMLabHandler) InstanceStats(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	stats, err := h.service.DomainStats(c.Request.Context(), actor, c.Param("instanceId"))
	if err != nil {
		writeVMLabError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "stats": stats})
}

func (h *VMLabHandler) ListSnapshots(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	snapshots, err := h.service.ListSnapshots(c.Request.Context(), actor, c.Param("instanceId"))
	if err != nil {
		writeVMLabError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "snapshots": snapshots})
}

func (h *VMLabHandler) CreateSnapshot(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	var body struct {
		Name string `json:"name"`
		Note string `json:"note"`
	}
	if err := json.NewDecoder(io.LimitReader(c.Request.Body, 8<<10)).Decode(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid snapshot request"})
		return
	}
	snapshots, err := h.service.CreateSnapshot(c.Request.Context(), actor, c.Param("instanceId"), body.Name, body.Note)
	if err != nil {
		writeVMLabError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "snapshots": snapshots})
}

func (h *VMLabHandler) RevertSnapshot(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	instance, err := h.service.RevertSnapshot(c.Request.Context(), actor, c.Param("instanceId"), c.Param("name"))
	if err != nil {
		writeVMLabError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "instance": instance})
}

func (h *VMLabHandler) DeleteSnapshot(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	snapshots, err := h.service.DeleteSnapshot(c.Request.Context(), actor, c.Param("instanceId"), c.Param("name"))
	if err != nil {
		writeVMLabError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "snapshots": snapshots})
}
