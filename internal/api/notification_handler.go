package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/notification"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

type NotificationHandler struct{ service *notification.Service }

func NewNotificationHandler(service *notification.Service) *NotificationHandler {
	return &NotificationHandler{service: service}
}

func RegisterNotificationRoutes(group *gin.RouterGroup, handler *NotificationHandler) {
	group.GET(generated.GinPath("notifications.read-state"), handler.ReadState)
	group.POST(generated.GinPath("notifications.mark-read"), handler.MarkRead)
	group.POST(generated.GinPath("notifications.mark-all-read"), handler.MarkAllRead)
	group.DELETE(generated.GinPath("notifications.mark-unread"), handler.MarkUnread)
}

func (h *NotificationHandler) actor(c *gin.Context) (string, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return "", false
	}
	return principal.ID, true
}

func (h *NotificationHandler) ReadState(c *gin.Context) {
	userID, ok := h.actor(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "notification service unavailable"})
		return
	}
	states, err := h.service.List(c.Request.Context(), userID)
	if err != nil {
		h.error(c, err)
		return
	}
	c.JSON(http.StatusOK, generated.V8NotificationReadState{Success: true, ReadIds: notification.SortedIDs(states)})
}

func (h *NotificationHandler) MarkRead(c *gin.Context) {
	userID, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8NotificationReadRequest
	if c.ShouldBindJSON(&input) != nil || strings.TrimSpace(input.NotificationId) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "notificationId is required"})
		return
	}
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "notification service unavailable"})
		return
	}
	if err := h.service.MarkRead(c.Request.Context(), userID, input.NotificationId, time.Now().UTC()); err != nil {
		h.error(c, err)
		return
	}
	h.ReadState(c)
}

func (h *NotificationHandler) MarkAllRead(c *gin.Context) {
	userID, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8NotificationReadAllRequest
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "notificationIds are invalid"})
		return
	}
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "notification service unavailable"})
		return
	}
	if err := h.service.MarkAllRead(c.Request.Context(), userID, input.NotificationIds, time.Now().UTC()); err != nil {
		h.error(c, err)
		return
	}
	h.ReadState(c)
}

func (h *NotificationHandler) MarkUnread(c *gin.Context) {
	userID, ok := h.actor(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "notification service unavailable"})
		return
	}
	if err := h.service.MarkUnread(c.Request.Context(), userID, c.Param("notificationId")); err != nil {
		h.error(c, err)
		return
	}
	h.ReadState(c)
}

func (h *NotificationHandler) error(c *gin.Context, err error) {
	status := http.StatusInternalServerError
	if errors.Is(err, notification.ErrInvalid) {
		status = http.StatusBadRequest
	}
	if errors.Is(err, notification.ErrUnavailable) {
		status = http.StatusServiceUnavailable
	}
	c.JSON(status, gin.H{"success": false, "message": err.Error()})
}
