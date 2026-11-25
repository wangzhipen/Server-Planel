package api

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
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
	if actor.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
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
	if actor.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return
	}
	hostID := c.Param("hostId")
	if allowed := h.visible(actor); allowed != nil && !allowed[hostID] {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "host not found"})
		return
	}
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

// HostTimeline is one host's story over the last hours, newest first:
// alerts that fired and cleared, fixes that ran, maintenance and change
// windows, and (for administrators) the changes made on it.
func (h *AlertCenterHandler) HostTimeline(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	hostID := c.Param("hostId")
	if allowed := h.visible(actor); allowed != nil && !allowed[hostID] {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "host not found"})
		return
	}
	hours, _ := strconv.Atoi(c.Query("hours"))
	if hours <= 0 || hours > 24*14 {
		hours = 24
	}
	ctx := c.Request.Context()
	until := time.Now().UTC()
	since := until.Add(-time.Duration(hours) * time.Hour)
	items := []TimelineItem{}
	// What could not be read is reported: an empty stretch must mean nothing happened.
	unread := []string{}
	events, _, err := h.Hub.List(ctx, alerthub.Filter{HostID: hostID, Limit: 500})
	if err != nil {
		unread = append(unread, "alerts")
	}
	for _, event := range events {
		if event.FirstAt.After(since) {
			items = append(items, TimelineItem{At: event.FirstAt, Kind: "alert", Title: event.Title, Detail: clipText(event.Text, 300), Level: event.Level, ID: event.ID, HostID: hostID})
		}
		if event.ResolvedAt != nil && event.ResolvedAt.After(since) {
			items = append(items, TimelineItem{At: *event.ResolvedAt, Kind: "resolved", Title: event.Title, ID: event.ID, HostID: hostID})
		}
		if fix := event.Remediation; fix != nil && fix.StartedAt.After(since) {
			who := "手动"
			if fix.Auto {
				who = "自动"
			}
			items = append(items, TimelineItem{At: fix.StartedAt, Kind: "fix", Title: fix.RunbookName, Detail: who + " · " + fix.Status, ID: event.ID, HostID: hostID})
		}
	}
	silences, err := h.Hub.Silences(ctx)
	if err != nil {
		unread = append(unread, "maintenance")
	}
	if err == nil {
		for _, silence := range silences {
			if silence.Kind == "" || len(silence.HostIDs) != 1 || silence.HostIDs[0] != hostID || silence.StartsAt == nil || silence.StartsAt.Before(since) {
				continue
			}
			detail := ""
			if silence.EndsAt != nil {
				detail = silence.EndsAt.UTC().Format(time.RFC3339)
			}
			items = append(items, TimelineItem{At: *silence.StartsAt, Kind: "maintenance", Title: silence.Name, Detail: detail, HostID: hostID})
		}
	}
	if h.Audit != nil && actor.Role == "admin" {
		changes, err := h.Audit.List(ctx, audit.Filter{HostID: hostID, Since: since, Until: until, Limit: 300})
		if err != nil {
			unread = append(unread, "changes")
		}
		for _, change := range changes {
			if !isChange(change, changes, h.ReadRoute) {
				continue
			}
			who := change.Username
			if who == "" {
				who = change.UserID
			}
			title := change.Action
			if title == "api.v8.request" {
				title = change.Message
			}
			items = append(items, TimelineItem{At: change.CreatedAt, Kind: "change", Title: title, Detail: clipText(strings.TrimSpace(strings.Join([]string{who, change.Target}, " · ")), 300), HostID: hostID})
		}
	}
	if h.Inventory != nil && hostID != "" {
		if assets, err := h.Inventory.Changes(ctx, hostID, 300); err == nil {
			items = append(items, assetItems(assets, since, until, hostID)...)
		}
	}
	if h.Launches != nil && hostID != "" {
		items = append(items, h.Launches(ctx, hostID, since, until)...)
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].At.After(items[j].At) })
	items = limitTimeline(mergeChanges(items), 300, 100)
	c.JSON(http.StatusOK, gin.H{"success": true, "items": items, "hours": hours, "unread": unread})
}

// mergeChanges folds a run of the same change, newest first, into one entry.
func mergeChanges(items []TimelineItem) []TimelineItem {
	merged := make([]TimelineItem, 0, len(items))
	count := 0
	flush := func() {
		if count > 1 {
			merged[len(merged)-1].Detail = strings.TrimSpace(merged[len(merged)-1].Detail + fmt.Sprintf(" (×%d)", count))
		}
	}
	for _, item := range items {
		if n := len(merged); n > 0 && item.Kind == "change" && merged[n-1].Kind == "change" && merged[n-1].Title == item.Title {
			count++
			continue
		}
		flush()
		merged = append(merged, item)
		count = 1
	}
	flush()
	return merged
}

// limitTimeline bounds the list so that many changes never push alerts out.
func limitTimeline(items []TimelineItem, total, changes int) []TimelineItem {
	kept := make([]TimelineItem, 0, len(items))
	seen := 0
	for _, item := range items {
		if item.Kind == "change" {
			if seen++; seen > changes {
				continue
			}
		}
		if len(kept) == total {
			break
		}
		kept = append(kept, item)
	}
	return kept
}

// ImpactItem is one thing that depends on a host.
type ImpactItem struct {
	// Kind: site, probe, cluster, app or container.
	Kind         string  `json:"kind"`
	Name         string  `json:"name"`
	Detail       string  `json:"detail,omitempty"`
	State        string  `json:"state,omitempty"`
	Link         string  `json:"link,omitempty"`
	Availability float64 `json:"availability,omitempty"`
}

// HostImpact answers "what breaks if this host is down".
func (h *AlertCenterHandler) HostImpact(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	hostID := c.Param("hostId")
	address := ""
	found := false
	if h.Hosts != nil {
		items, _ := h.Hosts.AccessibleHosts(actor)
		for _, item := range items {
			if item.ID == hostID {
				address, found = item.Address, true
				break
			}
		}
	}
	if !found {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "host not found"})
		return
	}
	items := []ImpactItem{}
	if h.Impact != nil {
		items = h.Impact(c.Request.Context(), actor, hostID, address)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "items": items})
}

// AcknowledgeAll acknowledges every firing alert the actor may see that
// nobody has acknowledged yet: the bell's "clear all". The alerts stay
// firing in the alert center until they resolve.
func (h *AlertCenterHandler) AcknowledgeAll(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	allowed := h.visible(actor)
	events, _, err := h.Hub.List(ctx, alerthub.Filter{State: alerthub.Firing, TopLevel: true, Limit: 500})
	if err != nil {
		writeAlertHubError(c, err)
		return
	}
	count := 0
	for _, event := range events {
		if event.AckBy != "" || !canSee(allowed, event) || !h.canOperate(actor, event) {
			continue
		}
		if _, err := h.Hub.Acknowledge(ctx, event.ID, actor.ID); err == nil {
			count++
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "acknowledged": count})
}
