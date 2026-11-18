package api

import (
	"net/http"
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

// LogAuditHandler serves the host events Agents ship (log audit LA1).
type LogAuditHandler struct {
	Service *logaudit.Service
	Audit   *audit.Service
	// CanHost reports whether a user may see a host.
	CanHost func(user hosts.User, hostID string) bool
	// VisibleHosts lists the hosts a non-admin user may see.
	VisibleHosts func(user hosts.User) []string
	// Supported reports whether a host's Agent ships events.
	Supported func(c *gin.Context, hostID string) bool
	// Changes finds the changes host events explain (LA2).
	Changes inventory.ChangeLog
	// Recording looks up a terminal recording.
	Recording func(id string) (RecordingRef, bool)
}

func RegisterLogAuditRoutes(group *gin.RouterGroup, handler *LogAuditHandler) {
	group.GET(generated.GinPath("logaudit.host.summary"), handler.Summary)
	group.GET(generated.GinPath("logaudit.events"), handler.Events)
	group.POST(generated.GinPath("logaudit.host.verify"), handler.Verify)
}

func (h *LogAuditHandler) ready(c *gin.Context) (hosts.User, bool) {
	actor, ok := actorFromContext(c)
	if !ok {
		return hosts.User{}, false
	}
	if h == nil || h.Service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "log audit unavailable"})
		return hosts.User{}, false
	}
	return actor, true
}

func (h *LogAuditHandler) canSee(actor hosts.User, hostID string) bool {
	return hosts.SeesAudit(actor.Role) || h.CanHost != nil && h.CanHost(actor, hostID)
}

// Summary is a host's "logins and audit" card; ?days= (1–90, default 7).
func (h *LogAuditHandler) Summary(c *gin.Context) {
	actor, ok := h.ready(c)
	if !ok {
		return
	}
	hostID := strings.TrimSpace(c.Param("hostId"))
	if hostID == "" || !h.canSee(actor, hostID) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "host not found"})
		return
	}
	days, _ := strconv.Atoi(c.Query("days"))
	summary, err := h.Service.Summary(c.Request.Context(), hostID, days)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "log audit unavailable"})
		return
	}
	supported := h.Supported == nil || h.Supported(c, hostID)
	c.JSON(http.StatusOK, gin.H{"success": true, "supported": supported, "summary": summary})
}

func parseTime(value string) time.Time {
	if value == "" {
		return time.Time{}
	}
	if at, err := time.Parse(time.RFC3339, value); err == nil {
		return at
	}
	return time.Time{}
}

// Events lists events: ?hostId= ?kind= (repeatable or comma separated)
// ?outcome= ?q= ?from= ?to= (RFC 3339) ?limit= (≤500) ?offset=.
func (h *LogAuditHandler) Events(c *gin.Context) {
	actor, ok := h.ready(c)
	if !ok {
		return
	}
	filter := logaudit.Filter{HostID: strings.TrimSpace(c.Query("hostId")), Outcome: c.Query("outcome"), Query: c.Query("q"), From: parseTime(c.Query("from")), To: parseTime(c.Query("to"))}
	if filter.HostID != "" && !h.canSee(actor, filter.HostID) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "host not found"})
		return
	}
	if !hosts.SeesAudit(actor.Role) && filter.HostID == "" {
		filter.Restricted = true
		if h.VisibleHosts != nil {
			filter.HostIDs = h.VisibleHosts(actor)
		}
	}
	for _, value := range c.QueryArray("kind") {
		for _, kind := range strings.Split(value, ",") {
			if kind = strings.TrimSpace(kind); kind != "" {
				filter.Kinds = append(filter.Kinds, kind)
			}
		}
	}
	filter.Limit, _ = strconv.Atoi(c.Query("limit"))
	filter.Offset, _ = strconv.Atoi(c.Query("offset"))
	events, total, err := h.Service.Store.List(c.Request.Context(), filter)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "log audit unavailable"})
		return
	}
	recordView(c, h.Audit, "host-audit-events")
	c.JSON(http.StatusOK, gin.H{"success": true, "events": events, "total": total, "kinds": logaudit.Kinds()})
}

// Verify checks a host's chain now (administrators).
func (h *LogAuditHandler) Verify(c *gin.Context) {
	actor, ok := h.ready(c)
	if !ok {
		return
	}
	if !hosts.SeesAudit(actor.Role) {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "administrator access is required"})
		return
	}
	hostID := strings.TrimSpace(c.Param("hostId"))
	result, err := h.Service.Verify(c.Request.Context(), hostID)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "log audit unavailable"})
		return
	}
	outcome := "success"
	if !result.Intact {
		outcome = "failed"
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "log_audit.verify", HostID: hostID, Target: hostID, Outcome: outcome, Message: "checked " + strconv.Itoa(result.Checked) + " host events"})
	c.JSON(http.StatusOK, gin.H{"success": true, "chain": result})
}
