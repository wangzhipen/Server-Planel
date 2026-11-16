package api

import (
	"errors"
	"net/http"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/duty"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/gin-gonic/gin"
)

// DutyHandler serves the dashboard's duty card (design D).
type DutyHandler struct {
	Duty  *duty.Service
	Audit *audit.Service
	// CanHost reports whether a user may see a host's items.
	CanHost func(user hosts.User, hostID string) bool
}

func RegisterDutyRoutes(group *gin.RouterGroup, handler *DutyHandler) {
	group.GET(generated.GinPath("dashboard.duty"), handler.Feed)
	group.POST(generated.GinPath("dashboard.duty.snooze"), handler.Snooze)
	group.POST(generated.GinPath("dashboard.duty.dismiss"), handler.Dismiss)
}

func (h *DutyHandler) viewer(c *gin.Context) (duty.Viewer, bool) {
	actor, ok := actorFromContext(c)
	if !ok {
		return duty.Viewer{}, false
	}
	if h == nil || h.Duty == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "duty feed unavailable"})
		return duty.Viewer{}, false
	}
	viewer := duty.Viewer{UserID: actor.ID, Role: actor.Role, ReadOnly: actor.Role == "readonly"}
	if h.CanHost != nil && actor.Role != "admin" {
		viewer.CanHost = func(hostID string) bool { return h.CanHost(actor, hostID) }
	}
	return viewer, true
}

func (h *DutyHandler) Feed(c *gin.Context) {
	viewer, ok := h.viewer(c)
	if !ok {
		return
	}
	feed, err := h.Duty.Feed(c.Request.Context(), viewer)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "duty feed unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "groups": feed.Groups, "streak": feed.Streak, "defaultOpen": feed.DefaultOpen, "unread": feed.Unread, "generatedAt": feed.GeneratedAt, "readOnly": feed.ReadOnly})
}

func (h *DutyHandler) Snooze(c *gin.Context)  { h.change(c, false) }
func (h *DutyHandler) Dismiss(c *gin.Context) { h.change(c, true) }

func (h *DutyHandler) change(c *gin.Context, dismiss bool) {
	viewer, ok := h.viewer(c)
	if !ok {
		return
	}
	var input generated.V8DutyStateInput
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&input); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid duty change"})
			return
		}
	}
	reason := input.Reason
	key := c.Param("key")
	action, call := "duty.snooze", h.Duty.Snooze
	if dismiss {
		action, call = "duty.dismiss", h.Duty.Dismiss
	}
	state, err := call(c.Request.Context(), viewer, key, reason)
	message := reason
	if err != nil {
		message = err.Error()
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: viewer.UserID, Role: viewer.Role, Action: action, Target: key, Outcome: outcomeOf(err), Message: message})
	switch {
	case errors.Is(err, duty.ErrReadOnly):
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "只读账号不能处理待办"})
	case errors.Is(err, duty.ErrInvalid):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "这条待办已不存在"})
	case err != nil:
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "duty feed unavailable"})
	default:
		h.Duty.Invalidate()
		c.JSON(http.StatusOK, gin.H{"success": true, "state": state})
	}
}
