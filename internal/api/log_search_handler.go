package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/logship"
	"github.com/dapenginfo/server-panel-v4/internal/oplog"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// LogSearchHandler serves operational log search, collection settings and
// the website attack summary (log audit LA3).
type LogSearchHandler struct {
	Store *oplog.Store
	Audit *audit.Service
	// CanHost reports whether a user may see a host.
	CanHost func(user hosts.User, hostID string) bool
	// VisibleHosts lists the hosts a non-admin user may see.
	VisibleHosts func(user hosts.User) []string
	// Host returns a host's platform ("linux", "windows") and whether its
	// Agent collects operational logs.
	Host func(c *gin.Context, hostID string) (platform string, supported bool, found bool)
	// RetentionShortened tells every administrator (LA5).
	RetentionShortened func(ctx context.Context, who server.Principal, what string, from, to int)
}

func RegisterLogSearchRoutes(group *gin.RouterGroup, handler *LogSearchHandler) {
	group.GET(generated.GinPath("logsearch.search"), handler.Search)
	group.GET(generated.GinPath("logsearch.context"), handler.Context)
	group.GET(generated.GinPath("logsearch.attacks"), handler.Attacks)
	group.GET(generated.GinPath("logsearch.settings"), handler.Settings)
	group.PUT(generated.GinPath("logsearch.settings.update"), handler.UpdateSettings)
	group.GET(generated.GinPath("logsearch.host.sources"), handler.Sources)
	group.PUT(generated.GinPath("logsearch.host.sources.update"), handler.UpdateSources)
}

func (h *LogSearchHandler) ready(c *gin.Context) (hosts.User, bool) {
	actor, ok := actorFromContext(c)
	if !ok {
		return hosts.User{}, false
	}
	if h == nil || h.Store == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "log search unavailable"})
		return hosts.User{}, false
	}
	return actor, true
}

func (h *LogSearchHandler) canSee(actor hosts.User, hostID string) bool {
	return hosts.SeesAudit(actor.Role) || h.CanHost != nil && h.CanHost(actor, hostID)
}

func splitList(c *gin.Context, name string) []string {
	out := []string{}
	for _, value := range c.QueryArray(name) {
		for _, item := range strings.Split(value, ",") {
			if item = strings.TrimSpace(item); item != "" {
				out = append(out, item)
			}
		}
	}
	return out
}

// scope is the hosts a request may search: nil (every host) for an
// administrator who named none, else the named or visible ones.
func (h *LogSearchHandler) scope(c *gin.Context, actor hosts.User) []string {
	named := splitList(c, "hosts")
	if len(named) > 0 {
		out := []string{}
		for _, id := range named {
			if h.canSee(actor, id) {
				out = append(out, id)
			}
		}
		return out
	}
	if hosts.SeesAudit(actor.Role) {
		return nil
	}
	if h.VisibleHosts == nil {
		return []string{}
	}
	if visible := h.VisibleHosts(actor); visible != nil {
		return visible
	}
	return []string{}
}

// Search: ?q= ?hosts= ?sources= ?level= ?from= ?to= ?before= ?limit=
// ?follow=1 (live follow) ?cluster=1 (group the matches into messages).
func (h *LogSearchHandler) Search(c *gin.Context) {
	actor, ok := h.ready(c)
	if !ok {
		return
	}
	query := oplog.Query{Hosts: h.scope(c, actor), Sources: splitList(c, "sources"), Level: c.Query("level"), Text: c.Query("q"), From: parseTime(c.Query("from")), To: parseTime(c.Query("to")), Before: c.Query("before"), Follow: c.Query("follow") == "1"}
	query.Limit, _ = strconv.Atoi(c.Query("limit"))
	if c.Query("cluster") == "1" {
		clusters, count, partial, err := h.Store.Cluster(c.Request.Context(), query)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "log search unavailable"})
			return
		}
		recordView(c, h.Audit, "operational-logs")
		c.JSON(http.StatusOK, gin.H{"success": true, "lines": []oplog.Line{}, "scanned": 0, "clusters": clusters, "clustered": count, "partial": partial})
		return
	}
	result, err := h.Store.Search(c.Request.Context(), query)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "log search unavailable"})
		return
	}
	recordView(c, h.Audit, "operational-logs")
	c.JSON(http.StatusOK, gin.H{"success": true, "lines": result.Lines, "next": result.Next, "partial": result.Partial, "scanned": result.Scanned})
}

// Context returns ?n= (default 50) lines either side of a line.
func (h *LogSearchHandler) Context(c *gin.Context) {
	actor, ok := h.ready(c)
	if !ok {
		return
	}
	id := c.Param("lineId")
	n, _ := strconv.Atoi(c.Query("n"))
	if n <= 0 {
		n = 50
	}
	lines, segment, err := h.Store.Context(c.Request.Context(), id, n)
	if errors.Is(err, oplog.ErrNotFound) || err == nil && !h.canSee(actor, segment.HostID) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "log line not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "log search unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "lines": lines, "lineId": id})
}

// Attacks summarises the access logs: ?days= (1–30, default 7) ?hosts=.
func (h *LogSearchHandler) Attacks(c *gin.Context) {
	actor, ok := h.ready(c)
	if !ok {
		return
	}
	days, _ := strconv.Atoi(c.Query("days"))
	if days <= 0 {
		days = 7
	}
	summary, err := h.Store.Attacks(c.Request.Context(), h.scope(c, actor), days)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "log search unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "summary": summary})
}

func (h *LogSearchHandler) settingsResponse(c *gin.Context, actor hosts.User) {
	settings, err := h.Store.Settings(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "log search unavailable"})
		return
	}
	usage, err := h.Store.Usage(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "log search unavailable"})
		return
	}
	if !hosts.SeesAudit(actor.Role) {
		// Only the hosts the user may see.
		per := map[string]int64{}
		for id, bytes := range usage.PerHost {
			if h.canSee(actor, id) {
				per[id] = bytes
			}
		}
		usage.PerHost = per
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": settings, "usage": usage})
}

// Settings returns the retention, the cap and what the logs use now.
func (h *LogSearchHandler) Settings(c *gin.Context) {
	actor, ok := h.ready(c)
	if !ok {
		return
	}
	h.settingsResponse(c, actor)
}

// UpdateSettings changes the retention (1–90 days) and cap (administrators).
func (h *LogSearchHandler) UpdateSettings(c *gin.Context) {
	actor, ok := h.ready(c)
	if !ok {
		return
	}
	if actor.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "administrator access is required"})
		return
	}
	var input oplog.Settings
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid settings"})
		return
	}
	previous, previousErr := h.Store.Settings(c.Request.Context())
	if err := h.Store.SaveSettings(c.Request.Context(), input); err != nil {
		status := http.StatusServiceUnavailable
		if errors.Is(err, oplog.ErrInvalid) {
			status = http.StatusBadRequest
		}
		c.JSON(status, gin.H{"success": false, "message": "retention must be 1–90 days and the cap 1–500 GB"})
		return
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "log_search.settings", Target: "operational-logs", Outcome: "success", Message: "retention " + strconv.Itoa(input.RetentionDays) + " days, cap " + strconv.FormatInt(input.CapBytes>>30, 10) + " GB"})
	if previousErr == nil && Shortened(previous.RetentionDays, input.RetentionDays) {
		principal, _ := server.CurrentPrincipal(c)
		audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: actor.ID, Username: principal.Username, Role: actor.Role, Action: "audit.retention.shorten", Target: "operational-logs", Outcome: "success", Message: strconv.Itoa(previous.RetentionDays) + " -> " + strconv.Itoa(input.RetentionDays) + " days"})
		if h.RetentionShortened != nil {
			h.RetentionShortened(c.Request.Context(), principal, "operational-logs", previous.RetentionDays, input.RetentionDays)
		}
	}
	h.settingsResponse(c, actor)
}

func (h *LogSearchHandler) host(c *gin.Context, actor hosts.User) (string, string, bool, bool) {
	hostID := strings.TrimSpace(c.Param("hostId"))
	if hostID == "" || !h.canSee(actor, hostID) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "host not found"})
		return "", "", false, false
	}
	platform, supported, found := "linux", true, true
	if h.Host != nil {
		platform, supported, found = h.Host(c, hostID)
	}
	if !found {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "host not found"})
		return "", "", false, false
	}
	return hostID, platform, supported, true
}

func (h *LogSearchHandler) sourcesResponse(c *gin.Context, hostID, platform string, supported bool) {
	sources, err := h.Store.Sources(c.Request.Context(), hostID)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "log search unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "sources": sources, "supported": supported, "platform": platform})
}

// Sources lists a host's operational log sources (none by default).
func (h *LogSearchHandler) Sources(c *gin.Context) {
	actor, ok := h.ready(c)
	if !ok {
		return
	}
	hostID, platform, supported, ok := h.host(c, actor)
	if !ok {
		return
	}
	h.sourcesResponse(c, hostID, platform, supported)
}

type logSourcesInput struct {
	Sources []struct {
		Kind   string `json:"kind"`
		Target string `json:"target"`
	} `json:"sources"`
}

// UpdateSources replaces a host's sources (administrators). Each must be a
// service, a container, or a log file under the allowed directories.
func (h *LogSearchHandler) UpdateSources(c *gin.Context) {
	actor, ok := h.ready(c)
	if !ok {
		return
	}
	if actor.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "administrator access is required"})
		return
	}
	hostID, platform, supported, ok := h.host(c, actor)
	if !ok {
		return
	}
	var input logSourcesInput
	if err := c.ShouldBindJSON(&input); err != nil || len(input.Sources) > logship.MaxOpsSources {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "at most " + strconv.Itoa(logship.MaxOpsSources) + " sources"})
		return
	}
	wanted := []oplog.Source{}
	names := []string{}
	for _, item := range input.Sources {
		source := protocol.OpsLogSource{Kind: strings.TrimSpace(item.Kind), Target: strings.TrimSpace(item.Target)}
		if oplog.PanelKind(source.Kind) {
			continue // the panel's own sources stay as they are
		}
		if !logship.ValidOpsSource(source, platform) {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "not a source this host can collect: " + source.Source(), "source": source.Source()})
			return
		}
		wanted = append(wanted, oplog.Source{Kind: source.Kind, Target: source.Target})
		names = append(names, source.Source())
	}
	if _, err := h.Store.SetSources(c.Request.Context(), hostID, wanted); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "log search unavailable"})
		return
	}
	message := "collect nothing"
	if len(names) > 0 {
		message = "collect " + strings.Join(names, ", ")
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "log_search.sources", HostID: hostID, Target: hostID, Outcome: "success", Message: message})
	h.sourcesResponse(c, hostID, platform, supported)
}
