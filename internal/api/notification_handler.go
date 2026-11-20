package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/notification"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

type NotificationHandler struct {
	service *notification.Service
	audit   audit.Recorder
}

func NewNotificationHandler(service *notification.Service, recorders ...audit.Recorder) *NotificationHandler {
	handler := &NotificationHandler{service: service}
	if len(recorders) > 0 {
		handler.audit = recorders[0]
	}
	return handler
}

func RegisterNotificationRoutes(group *gin.RouterGroup, handler *NotificationHandler) {
	group.GET(generated.GinPath("notifications.read-state"), handler.ReadState)
	group.POST(generated.GinPath("notifications.mark-read"), handler.MarkRead)
	group.POST(generated.GinPath("notifications.mark-all-read"), handler.MarkAllRead)
	group.DELETE(generated.GinPath("notifications.mark-unread"), handler.MarkUnread)
	group.GET(generated.GinPath("notifications.webhook.get"), handler.WebhookSettings)
	group.PUT(generated.GinPath("notifications.webhook.save"), handler.SaveWebhookSettings)
	group.POST(generated.GinPath("notifications.webhook.test"), handler.TestWebhook)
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

func (h *NotificationHandler) WebhookSettings(c *gin.Context) {
	if _, ok := h.admin(c); !ok {
		return
	}
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "notification service unavailable"})
		return
	}
	config, err := h.service.Webhook(c.Request.Context())
	if err != nil {
		h.error(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": config})
}

func (h *NotificationHandler) SaveWebhookSettings(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	var input generated.V8NotificationWebhookInput
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid webhook settings"})
		return
	}
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "notification service unavailable"})
		return
	}
	config, err := h.service.SaveWebhook(c.Request.Context(), input.Enabled, input.Endpoint)
	if err != nil {
		h.error(c, err)
		return
	}
	h.record(c.Request.Context(), principal, "notification.webhook.update", "success")
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": config})
}

func (h *NotificationHandler) TestWebhook(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "notification service unavailable"})
		return
	}
	err := h.service.TestWebhook(c.Request.Context())
	if err != nil {
		h.record(c.Request.Context(), principal, "notification.webhook.test", "failed")
		h.error(c, err)
		return
	}
	h.record(c.Request.Context(), principal, "notification.webhook.test", "success")
	config, configErr := h.service.Webhook(c.Request.Context())
	if configErr != nil {
		h.error(c, configErr)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": config})
}

func (h *NotificationHandler) admin(c *gin.Context) (server.Principal, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return server.Principal{}, false
	}
	if principal.Role != "admin" {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "message": "administrator access required"})
		return server.Principal{}, false
	}
	return principal, true
}

func (h *NotificationHandler) record(ctx context.Context, principal server.Principal, action, outcome string) {
	if h == nil || h.audit == nil {
		return
	}
	_ = h.audit.Record(ctx, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: action, Target: "loopback-webhook", Outcome: outcome, CreatedAt: time.Now().UTC()})
}

func (h *NotificationHandler) error(c *gin.Context, err error) {
	attachCause(c, err)
	status := http.StatusInternalServerError
	if errors.Is(err, notification.ErrInvalid) {
		status = http.StatusBadRequest
	}
	if errors.Is(err, notification.ErrUnavailable) {
		status = http.StatusServiceUnavailable
	}
	message := err.Error()
	if !errors.Is(err, notification.ErrInvalid) && !errors.Is(err, notification.ErrWebhookDisabled) && !errors.Is(err, notification.ErrUnavailable) {
		message = "notification operation failed"
	}
	if strings.Contains(message, "receiver returned HTTP") {
		status = http.StatusBadGateway
	}
	if strings.Contains(message, "receiver timed out") {
		status = http.StatusGatewayTimeout
	}
	if strings.Contains(message, "receiver connection failed") {
		status = http.StatusBadGateway
	}
	if errors.Is(err, notification.ErrWebhookDisabled) {
		status = http.StatusConflict
		message = "notification webhook is disabled"
	}
	c.JSON(status, gin.H{"success": false, "message": message, "retryable": status == http.StatusBadGateway || status == http.StatusGatewayTimeout})
}
