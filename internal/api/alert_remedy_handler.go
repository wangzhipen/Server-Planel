package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/remedy"
	"github.com/dapenginfo/server-panel-v4/internal/runbook"
	"github.com/gin-gonic/gin"
)

// eventWithMembers reads an alert the actor may see; an incident comes with
// its alerts.
func (h *AlertCenterHandler) eventWithMembers(c *gin.Context) (alerthub.Event, bool) {
	actor, ok := actorFromContext(c)
	if !ok {
		return alerthub.Event{}, false
	}
	event, ok := h.event(c, actor)
	if !ok {
		return alerthub.Event{}, false
	}
	if event.Source == alerthub.SourceIncident {
		for _, member := range h.Hub.Members(c.Request.Context(), event.ID) {
			if canSee(h.visible(actor), member) {
				event.Members = append(event.Members, member)
			}
		}
	}
	return event, true
}

// Remedy is what the alert center suggests for an alert: the AI's analysis,
// similar cases and (for administrators) the runbooks that fit.
func (h *AlertCenterHandler) Remedy(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	event, ok := h.eventWithMembers(c)
	if !ok {
		return
	}
	if h.Remedies == nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "suggestions": remedy.Suggestions{}, "event": event})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "suggestions": h.Remedies.Suggest(c.Request.Context(), event, actor.Role == "admin"), "event": event})
}

// Remediate runs a runbook against an alert (administrators). The request
// carries the approval: confirm, and the number of steps reviewed.
func (h *AlertCenterHandler) Remediate(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if actor.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return
	}
	var input struct {
		RunbookID string `json:"runbookId"`
		HostID    string `json:"hostId"`
		Steps     int    `json:"steps"`
		Confirm   bool   `json:"confirm"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || !input.Confirm {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "review the steps and confirm"})
		return
	}
	event, ok := h.eventWithMembers(c)
	if !ok {
		return
	}
	if h.Remedies == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "remediation is unavailable"})
		return
	}
	updated, task, err := h.Remedies.Remediate(c.Request.Context(), actor, event, input.RunbookID, input.HostID, input.Steps)
	outcome, message := "success", ""
	if err != nil {
		outcome, message = "failed", err.Error()
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "alert.remediate", HostID: input.HostID, Target: event.Title + " · " + input.RunbookID, Outcome: outcome, Message: message})
	switch {
	case errors.Is(err, remedy.ErrInvalid), errors.Is(err, runbook.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, remedy.ErrConflict):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error()})
	case err != nil:
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": err.Error()})
	default:
		c.JSON(http.StatusAccepted, gin.H{"success": true, "event": updated, "task": task})
	}
}

// StartMaintenance puts a host into maintenance: its alerts are recorded but
// not sent until the time is up or maintenance is ended (administrators).
func (h *AlertCenterHandler) StartMaintenance(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input struct {
		HostID  string `json:"hostId"`
		Minutes int    `json:"minutes"`
		Note    string `json:"note"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || input.HostID == "" || input.Minutes < 5 || input.Minutes > 7*24*60 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "pick a host and 5 minutes to 7 days"})
		return
	}
	if allowed := h.visible(actor); allowed != nil && !allowed[input.HostID] {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "host not found"})
		return
	}
	name := strings.TrimSpace(input.Note)
	if name == "" {
		name = "维护中"
	}
	if len([]rune(name)) > 60 {
		name = string([]rune(name)[:60])
	}
	silence, err := h.Hub.Maintain(c.Request.Context(), input.HostID, alerthub.KindMaintenance, name, time.Now().Add(time.Duration(input.Minutes)*time.Minute), actor.ID)
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "alert.maintenance.start", HostID: input.HostID, Target: fmt.Sprintf("%d min · %s", input.Minutes, name), Outcome: outcomeOf(err)})
	if err != nil {
		writeAlertHubError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "silence": silence})
}

// EndMaintenance takes a host out of maintenance now; alerts that are still
// firing are notified within a minute.
func (h *AlertCenterHandler) EndMaintenance(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	hostID := c.Param("hostId")
	err := h.Hub.EndMaintenance(c.Request.Context(), hostID, alerthub.KindMaintenance, 0)
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "alert.maintenance.end", HostID: hostID, Outcome: outcomeOf(err)})
	if err != nil {
		writeAlertHubError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func outcomeOf(err error) string {
	if err != nil {
		return "failed"
	}
	return "success"
}

// Noise lists the alerts of the last 30 days that fire often and mostly
// clear by themselves, worth a looser rule or a silence.
func (h *AlertCenterHandler) Noise(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	allowed := h.visible(actor)
	items := []alerthub.Noise{}
	for _, item := range h.Hub.Noise(c.Request.Context()) {
		if allowed == nil || item.HostID == "" || allowed[item.HostID] {
			items = append(items, item)
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "items": items})
}
