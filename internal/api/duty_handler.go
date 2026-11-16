package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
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
	// Handovers reads the saved daily handovers, newest first.
	Handovers func(ctx context.Context, limit int) ([]core.Report, error)
}

func RegisterDutyRoutes(group *gin.RouterGroup, handler *DutyHandler) {
	group.GET(generated.GinPath("dashboard.duty"), handler.Feed)
	group.POST(generated.GinPath("dashboard.duty.snooze"), handler.Snooze)
	group.POST(generated.GinPath("dashboard.duty.dismiss"), handler.Dismiss)
	group.GET(generated.GinPath("dashboard.handover.latest"), handler.HandoverLatest)
	group.GET(generated.GinPath("dashboard.handover"), handler.HandoverList)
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

// HandoverLatest is the newest daily handover (null before the first);
// HandoverList the history (limit, default 30, at most 100). Admin only:
// a handover covers every host.
func (h *DutyHandler) HandoverLatest(c *gin.Context) {
	items, ok := h.handovers(c, 1)
	if !ok {
		return
	}
	var latest any
	if len(items) > 0 {
		latest = items[0]
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "handover": latest})
}

func (h *DutyHandler) HandoverList(c *gin.Context) {
	limit, _ := strconv.Atoi(c.Query("limit"))
	if limit <= 0 {
		limit = 30
	}
	items, ok := h.handovers(c, min(limit, 100))
	if !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "handovers": items})
}

func (h *DutyHandler) handovers(c *gin.Context, limit int) ([]gin.H, bool) {
	if !requireAdmin(c) {
		return nil, false
	}
	if h == nil || h.Handovers == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "handover unavailable"})
		return nil, false
	}
	reports, err := h.Handovers(c.Request.Context(), limit)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "handover unavailable"})
		return nil, false
	}
	out := []gin.H{}
	for _, report := range reports {
		out = append(out, gin.H{"id": report.ID, "title": report.Title, "summary": report.Summary, "text": report.Content, "createdAt": report.CreatedAt})
	}
	return out, true
}
