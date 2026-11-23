package api

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/inventory"
	"github.com/dapenginfo/server-panel-v4/internal/logaudit"
	"github.com/gin-gonic/gin"
)

// The unified audit timeline and request chains (log audit LA2): what people
// did in the panel and what happened on hosts, in one list; and for one
// panel request, everything it led to — the commands sent, what the Agent's
// ledger said, the host events they caused, the changes those made.

// RecordingRef is a terminal recording an event points into.
type RecordingRef struct {
	ID        string    `json:"id"`
	HostID    string    `json:"hostId"`
	UserID    string    `json:"userId"`
	Username  string    `json:"username"`
	StartedAt time.Time `json:"startedAt"`
	EndedAt   time.Time `json:"endedAt,omitempty"`
}

// AuditTimelineItem is one entry of the unified timeline: a panel operation or a
// host event (with who it was by).
type AuditTimelineItem struct {
	ID          string                `json:"id"`
	Layer       string                `json:"layer"` // panel | host
	At          time.Time             `json:"at"`
	Panel       *audit.Event          `json:"panel,omitempty"`
	Host        *logaudit.Event       `json:"host,omitempty"`
	Attribution *logaudit.Attribution `json:"attribution,omitempty"`
}

const (
	timelineDefaultLimit = 50
	timelineMaxLimit     = 200
)

// RegisterAuditTimelineRoutes adds the timeline, chain and event routes.
func RegisterAuditTimelineRoutes(group *gin.RouterGroup, handler *LogAuditHandler) {
	group.GET(generated.GinPath("audit.timeline"), handler.Timeline)
	group.GET(generated.GinPath("audit.trace"), handler.Trace)
	group.GET(generated.GinPath("logaudit.event"), handler.Event)
}

func sinceParam(value string, now time.Time) time.Time {
	value = strings.TrimSpace(value)
	if value == "" {
		return now.Add(-7 * 24 * time.Hour)
	}
	if days, ok := strings.CutSuffix(value, "d"); ok {
		if n, err := strconv.Atoi(days); err == nil && n > 0 && n <= 3650 {
			return now.Add(-time.Duration(n) * 24 * time.Hour)
		}
	}
	if duration, err := time.ParseDuration(value); err == nil && duration > 0 {
		return now.Add(-duration)
	}
	if at, err := time.Parse(time.RFC3339, value); err == nil {
		return at
	}
	return now.Add(-7 * 24 * time.Hour)
}

// hostEventsExcluded are the Agent's ledger entries: a chain shows them as
// the confirmation state of each command, not as host events.
var hostEventsExcluded = []string{logaudit.KindAgentCommand}

// Timeline merges panel operations and host events, newest first. Members
// see their own operations and the host events attributed to them on hosts
// they can see; administrators see everything.
func (h *LogAuditHandler) Timeline(c *gin.Context) {
	actor, ok := h.ready(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	now := time.Now().UTC()
	limit, _ := strconv.Atoi(c.Query("limit"))
	if limit <= 0 {
		limit = timelineDefaultLimit
	}
	limit = min(limit, timelineMaxLimit)
	since := sinceParam(c.Query("since"), now)
	before := now.Add(time.Second)
	if value := strings.TrimSpace(c.Query("before")); value != "" {
		if at, err := time.Parse(time.RFC3339Nano, value); err == nil {
			before = at
		}
	}
	hostID := strings.TrimSpace(c.Query("hostId"))
	if hostID != "" && !h.canSee(actor, hostID) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "host not found"})
		return
	}
	userID := strings.TrimSpace(c.Query("userId"))
	if !hosts.SeesAudit(actor.Role) {
		userID = actor.ID
	}
	layer := c.Query("layer")
	items := []AuditTimelineItem{}
	panelMore, hostMore := false, false
	if layer != "host" && h.Audit != nil {
		filter := audit.Filter{HostID: hostID, UserID: userID, Since: since, Until: before.Add(-time.Microsecond), IncludeSystem: c.Query("system") == "1", Limit: limit + 1}
		events, err := h.Audit.List(ctx, filter)
		if err != nil {
			attachCause(c, err)
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "audit unavailable"})
			return
		}
		panelMore = len(events) > limit
		for index := range events {
			event := events[index]
			if !event.CreatedAt.Before(before) {
				continue
			}
			items = append(items, AuditTimelineItem{ID: "p:" + event.ID, Layer: "panel", At: event.CreatedAt.UTC(), Panel: &event})
		}
	}
	if layer != "panel" {
		filter := logaudit.Filter{HostID: hostID, From: since, To: before, Limit: limit + 1, ExcludeKinds: hostEventsExcluded, AttributedTo: userID}
		if !hosts.SeesAudit(actor.Role) && hostID == "" {
			filter.Restricted = true
			if h.VisibleHosts != nil {
				filter.HostIDs = h.VisibleHosts(actor)
			}
		}
		if kind := strings.TrimSpace(c.Query("kind")); kind != "" {
			filter.Kinds = strings.Split(kind, ",")
		}
		events, _, err := h.Service.Store.List(ctx, filter)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "log audit unavailable"})
			return
		}
		hostMore = len(events) > limit
		attributions, _ := h.Service.Store.Attributions(ctx, eventIDs(events))
		for index := range events {
			event := events[index]
			item := AuditTimelineItem{ID: "h:" + event.ID, Layer: "host", At: event.At, Host: &event}
			if attribution, ok := attributions[event.ID]; ok {
				item.Attribution = &attribution
			}
			items = append(items, item)
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].At.After(items[j].At) })
	hasMore := panelMore || hostMore || len(items) > limit
	if len(items) > limit {
		items = items[:limit]
	}
	next := ""
	if hasMore && len(items) > 0 {
		next = items[len(items)-1].At.Format(time.RFC3339Nano)
	}
	recordView(c, h.Audit, "audit-timeline")
	c.JSON(http.StatusOK, gin.H{"success": true, "items": items, "hasMore": hasMore, "next": next})
}

func eventIDs(events []logaudit.Event) []string {
	ids := make([]string, 0, len(events))
	for _, event := range events {
		ids = append(ids, event.ID)
	}
	return ids
}

// Trace is everything one panel request led to. Administrators may open any
// request; members only their own.
func (h *LogAuditHandler) Trace(c *gin.Context) {
	actor, ok := h.ready(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	traceID := strings.TrimSpace(c.Param("traceId"))
	if traceID == "" || len(traceID) > 120 {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "request not found"})
		return
	}
	dispatches, err := h.Service.Store.DispatchesByTrace(ctx, traceID)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "log audit unavailable"})
		return
	}
	hostEvents, _, err := h.Service.Store.List(ctx, logaudit.Filter{TraceID: traceID, Limit: 200, ExcludeKinds: hostEventsExcluded})
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "log audit unavailable"})
		return
	}
	if !hosts.SeesAudit(actor.Role) {
		if len(dispatches) == 0 {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "request not found"})
			return
		}
		for _, d := range dispatches {
			if d.UserID != actor.ID {
				c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "request not found"})
				return
			}
		}
		visible := hostEvents[:0]
		for _, event := range hostEvents {
			if h.canSee(actor, event.HostID) {
				visible = append(visible, event)
			}
		}
		hostEvents = visible
	}
	if len(dispatches) == 0 && len(hostEvents) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "request not found"})
		return
	}
	attributions, _ := h.Service.Store.Attributions(ctx, eventIDs(hostEvents))
	if !hosts.SeesAudit(actor.Role) {
		filtered := make(map[string]logaudit.Attribution, len(attributions))
		for k, v := range attributions {
			if v.UserID == actor.ID {
				filtered[k] = v
			}
		}
		attributions = filtered
	}
	changes := h.changesFor(ctx, hostEvents)
	// The panel operation itself: the operator's audited actions on that
	// host around the first command (operations are not stored with their
	// request ID).
	panelEvents := []audit.Event{}
	if h.Audit != nil && len(dispatches) > 0 {
		first, last := dispatches[0], dispatches[len(dispatches)-1]
		events, err := h.Audit.List(ctx, audit.Filter{UserID: first.UserID, HostID: first.HostID, Since: first.SentAt.Add(-15 * time.Second), Until: last.SentAt.Add(15 * time.Second), IncludeSystem: true, Limit: 20})
		if err == nil {
			for _, event := range events {
				if event.Action == "api.v8.request" && (strings.HasPrefix(event.Message, "GET ") || strings.HasPrefix(event.Message, "HEAD ")) {
					continue
				}
				panelEvents = append(panelEvents, event)
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "traceId": traceID, "dispatches": dispatches, "hostEvents": hostEvents, "attributions": attributions, "changes": changes, "panelEvents": panelEvents})
}

// changesFor lists the changes host events explain.
func (h *LogAuditHandler) changesFor(ctx context.Context, events []logaudit.Event) []inventory.Change {
	out := []inventory.Change{}
	if h.Changes == nil || len(events) == 0 {
		return out
	}
	byHost := map[string][]string{}
	for _, event := range events {
		byHost[event.HostID] = append(byHost[event.HostID], event.ID)
	}
	for hostID, ids := range byHost {
		if list, err := h.Changes.Query(ctx, inventory.ChangeQuery{HostID: hostID, HostEventIDs: ids, Limit: 100}); err == nil {
			out = append(out, list...)
		}
	}
	return out
}

// Event is one host event with who it was by, the command behind it, the
// changes it explains and the recording it happened in.
func (h *LogAuditHandler) Event(c *gin.Context) {
	actor, ok := h.ready(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	event, found, err := h.Service.Store.Event(ctx, strings.TrimSpace(c.Param("eventId")))
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "log audit unavailable"})
		return
	}
	if !found || !h.canSee(actor, event.HostID) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "event not found"})
		return
	}
	response := gin.H{"success": true, "event": event, "changes": h.changesFor(ctx, []logaudit.Event{event})}
	attributions, _ := h.Service.Store.Attributions(ctx, []string{event.ID})
	if attribution, ok := attributions[event.ID]; ok && (hosts.SeesAudit(actor.Role) || attribution.UserID == actor.ID) {
		response["attribution"] = attribution
		if attribution.CommandID != "" {
			if dispatch, ok, _ := h.Service.Store.DispatchByID(ctx, attribution.CommandID); ok && (hosts.SeesAudit(actor.Role) || dispatch.UserID == actor.ID) {
				response["dispatch"] = dispatch
			}
		}
		if attribution.RecordingID != "" && h.Recording != nil {
			if ref, ok := h.Recording(attribution.RecordingID); ok && (hosts.SeesAudit(actor.Role) || ref.UserID == actor.ID) {
				response["recording"] = ref
			}
		}
	}
	c.JSON(http.StatusOK, response)
}
