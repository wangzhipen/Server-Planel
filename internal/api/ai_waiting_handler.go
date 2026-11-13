package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// The "waiting for me" list (plan A2): the signed-in user's AI changes that
// wait for a confirmation, wherever they were proposed. Each is confirmed or
// declined here by id, inside the signed-in session; notifications only
// link to this list.

func (h *AIExtraHandler) WaitingList(c *gin.Context) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return
	}
	if h == nil || h.Core == nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "items": []core.WaitingAction{}})
		return
	}
	items, err := h.Core.Waiting(c.Request.Context(), principal.ID)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "AI service unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "items": items})
}

func (h *AIExtraHandler) WaitingConfirm(c *gin.Context) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return
	}
	if h == nil || h.Core == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "AI service unavailable"})
		return
	}
	var input struct {
		HighRisk bool `json:"highRisk"`
	}
	_ = c.ShouldBindJSON(&input)
	result, err := h.Core.ConfirmWaiting(c.Request.Context(), principal.ID, principal.Role, c.Param("actionId"), input.HighRisk)
	outcome := "success"
	if err != nil || result["status"] != "success" {
		outcome = "failed"
	}
	target, _ := result["tool"].(string)
	message := "AI action confirmed from the waiting list"
	if outcome == "failed" {
		if detail := waitingFailure(result, err); detail != "" {
			message += ": " + detail
		}
	}
	hostID, _ := result["hostId"].(string)
	if err == nil || !errors.Is(err, core.ErrWaitingL3) {
		audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Role: principal.Role, Action: "ai.action.confirm", HostID: hostID, Target: target, Outcome: outcome, Message: message})
	}
	if err != nil {
		writeWaitingError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "action": result})
}

func (h *AIExtraHandler) WaitingReject(c *gin.Context) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return
	}
	if h == nil || h.Core == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "AI service unavailable"})
		return
	}
	if err := h.Core.RejectWaiting(c.Request.Context(), principal.ID, c.Param("actionId")); err != nil {
		writeWaitingError(c, err)
		return
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Role: principal.Role, Action: "ai.action.reject", Outcome: "success", Message: "AI action declined from the waiting list"})
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// waitingFailure is why a change confirmed from the waiting list did not run,
// for the audit entry: the host's error, or the refusal.
func waitingFailure(result map[string]any, err error) string {
	if err != nil {
		return err.Error()
	}
	if detail, ok := result["error"].(string); ok {
		return strings.TrimSpace(detail)
	}
	if detail := result["error"]; detail != nil {
		return fmt.Sprint(detail)
	}
	return ""
}

func writeWaitingError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, core.ErrActionNotFound), errors.Is(err, core.ErrActionDenied):
		// Somebody else's id answers the same as a missing one.
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "这项修改不存在、已处理或已过期"})
	case errors.Is(err, core.ErrWaitingL3):
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "AI_CONFIRM_HIGH_RISK", "message": "这是高危修改，需要再确认一次"})
	case errors.Is(err, core.ErrHostAIOff), errors.Is(err, core.ErrHostAIReadOnly):
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": err.Error()})
	default:
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
	}
}
