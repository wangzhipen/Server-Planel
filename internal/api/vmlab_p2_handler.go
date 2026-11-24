package api

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/vmlab"
	"github.com/gin-gonic/gin"
)

func (h *VMLabHandler) ResizeInstance(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	var spec vmlab.ResizeSpec
	if err := json.NewDecoder(io.LimitReader(c.Request.Body, 8<<10)).Decode(&spec); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid resize payload"})
		return
	}
	instance, err := h.service.Resize(c.Request.Context(), actor, c.Param("instanceId"), spec)
	if err != nil {
		writeVMLabError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "instance": instance})
}

func (h *VMLabHandler) ListBackups(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	backups, err := h.service.ListBackups(c.Request.Context(), actor, c.Param("instanceId"))
	if err != nil {
		writeVMLabError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "backups": backups})
}

func (h *VMLabHandler) CreateBackup(c *gin.Context) {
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
	}
	if err := json.NewDecoder(io.LimitReader(c.Request.Body, 4<<10)).Decode(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid backup payload"})
		return
	}
	backups, err := h.service.CreateBackup(c.Request.Context(), actor, c.Param("instanceId"), body.Name)
	if err != nil {
		writeVMLabError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "backups": backups})
}

func (h *VMLabHandler) DeleteBackup(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	backups, err := h.service.DeleteBackup(c.Request.Context(), actor, c.Param("instanceId"), c.Param("name"))
	if err != nil {
		writeVMLabError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "backups": backups})
}

func (h *VMLabHandler) ChangeMedia(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	var spec vmlab.MediaSpec
	if err := json.NewDecoder(io.LimitReader(c.Request.Body, 4<<10)).Decode(&spec); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid media payload"})
		return
	}
	state, err := h.service.ChangeMedia(c.Request.Context(), actor, c.Param("instanceId"), spec)
	if err != nil {
		writeVMLabError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "state": state})
}

func (h *VMLabHandler) SetEgress(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	var body struct {
		Isolate bool `json:"isolate"`
	}
	if err := json.NewDecoder(io.LimitReader(c.Request.Body, 4<<10)).Decode(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid egress payload"})
		return
	}
	isolated, err := h.service.SetInstanceEgress(c.Request.Context(), actor, c.Param("instanceId"), body.Isolate)
	if err != nil {
		writeVMLabError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "isolated": isolated})
}

func (h *VMLabHandler) InstanceVNC(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	display, isolated, err := h.service.VNCDisplay(c.Request.Context(), actor, c.Param("instanceId"))
	if err != nil {
		writeVMLabError(c, err)
		return
	}
	ttl, _ := h.service.GetTTL(c.Request.Context(), actor, c.Param("instanceId"))
	c.JSON(http.StatusOK, gin.H{"success": true, "vncDisplay": display, "isolated": isolated, "expiresAt": ttl})
}

func (h *VMLabHandler) SetTTL(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	var body struct {
		Hours int `json:"hours"`
	}
	if err := json.NewDecoder(io.LimitReader(c.Request.Body, 4<<10)).Decode(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid ttl payload"})
		return
	}
	exp, err := h.service.SetTTL(c.Request.Context(), actor, c.Param("instanceId"), body.Hours)
	if err != nil {
		writeVMLabError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "expiresAt": exp})
}

func (h *VMLabHandler) GetQuota(c *gin.Context) {
	if _, ok := actorFromContext(c); !ok {
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "quota": h.service.GetUserQuota()})
}

func (h *VMLabHandler) SetQuota(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		writeVMLabOff(c)
		return
	}
	var q vmlab.UserQuota
	if err := json.NewDecoder(io.LimitReader(c.Request.Body, 4<<10)).Decode(&q); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid quota payload"})
		return
	}
	saved, err := h.service.SetUserQuota(actor, q)
	if err != nil {
		writeVMLabError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "quota": saved})
}
