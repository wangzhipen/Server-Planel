package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/blackbox"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/gin-gonic/gin"
)

// BlackboxHandler exposes sealed host flight-recorder segments (O2) for
// inspection and manual sealing.
type BlackboxHandler struct {
	Store       *blackbox.Store
	Hosts       *hosts.AccessResolver
	RequestSeal func(ctx context.Context, hostID, reason, detail string, at time.Time) error
}

func RegisterBlackboxRoutes(group *gin.RouterGroup, handler *BlackboxHandler) {
	if handler == nil {
		return
	}
	group.GET("/hosts/:hostId/blackbox", handler.List)
	group.GET("/hosts/:hostId/blackbox/:segmentId", handler.Get)
	group.POST("/hosts/:hostId/blackbox/seal", handler.Seal)
}

func (h *BlackboxHandler) authorize(c *gin.Context, write bool) (hosts.User, string, bool) {
	actor, ok := actorFromContext(c)
	if !ok {
		return hosts.User{}, "", false
	}
	if write && strings.EqualFold(actor.Role, "readonly") {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "read-only account cannot seal blackbox"})
		return hosts.User{}, "", false
	}
	hostID := strings.TrimSpace(c.Param("hostId"))
	if hostID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "hostId is required"})
		return hosts.User{}, "", false
	}
	if h.Hosts != nil {
		if _, err := h.Hosts.AuthorizeHost(actor, hostID); err != nil {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
			return hosts.User{}, "", false
		}
	}
	if h.Store == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "blackbox store unavailable"})
		return hosts.User{}, "", false
	}
	return actor, hostID, true
}

func (h *BlackboxHandler) List(c *gin.Context) {
	_, hostID, ok := h.authorize(c, false)
	if !ok {
		return
	}
	items, err := h.Store.List(c.Request.Context(), hostID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "failed to list blackbox segments"})
		return
	}
	if items == nil {
		items = []blackbox.Meta{}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "segments": items})
}

func (h *BlackboxHandler) Get(c *gin.Context) {
	_, hostID, ok := h.authorize(c, false)
	if !ok {
		return
	}
	segmentID := strings.TrimSpace(c.Param("segmentId"))
	meta, seg, err := h.Store.Get(c.Request.Context(), hostID, segmentID)
	if errors.Is(err, blackbox.ErrNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "blackbox segment not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "failed to read blackbox segment"})
		return
	}
	summary := blackbox.Summarize(seg)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"meta":    meta,
		"segment": seg,
		"summary": summary,
	})
}

func (h *BlackboxHandler) Seal(c *gin.Context) {
	_, hostID, ok := h.authorize(c, true)
	if !ok {
		return
	}
	var body struct {
		Detail string `json:"detail"`
	}
	_ = c.ShouldBindJSON(&body)
	if h.RequestSeal == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "blackbox sealing unavailable"})
		return
	}
	detail := strings.TrimSpace(body.Detail)
	if detail == "" {
		detail = "manual capture"
	}
	if err := h.RequestSeal(c.Request.Context(), hostID, "manual", detail, time.Now().UTC()); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
