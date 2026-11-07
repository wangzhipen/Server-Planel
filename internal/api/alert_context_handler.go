package api

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/logcluster"
	"github.com/gin-gonic/gin"
)

// correlationWindow is how far before an alert changes and other alerts
// count as related.
const correlationWindow = 30 * time.Minute

// TimelineItem is one entry of an alert's timeline: the alert itself, other
// alerts around it, and changes made shortly before it.
type TimelineItem struct {
	At     time.Time `json:"at"`
	Kind   string    `json:"kind"` // alert | related | resolved | change
	Title  string    `json:"title"`
	Detail string    `json:"detail,omitempty"`
	Level  string    `json:"level,omitempty"`
	ID     string    `json:"id,omitempty"`
	HostID string    `json:"hostId,omitempty"`
}

// Correlate builds the timeline of event: alerts on the same host (or from
// the same source, for an alert without a host) from 30 minutes before to
// 30 minutes after it started, and the changes recorded in that host's audit
// log from 30 minutes before it until it started.
func Correlate(event alerthub.Event, others []alerthub.Event, changes []audit.Event, readRoute func(path, method string) bool) []TimelineItem {
	from, to := event.FirstAt.Add(-correlationWindow), event.FirstAt.Add(correlationWindow)
	items := []TimelineItem{{At: event.FirstAt, Kind: "alert", Title: event.Title, Detail: event.Text, Level: event.Level, ID: event.ID, HostID: event.HostID}}
	if event.ResolvedAt != nil {
		items = append(items, TimelineItem{At: *event.ResolvedAt, Kind: "resolved", Title: event.Title, ID: event.ID, HostID: event.HostID})
	}
	for _, other := range others {
		if other.ID == event.ID || other.FirstAt.Before(from) || other.FirstAt.After(to) {
			continue
		}
		items = append(items, TimelineItem{At: other.FirstAt, Kind: "related", Title: other.Title, Detail: clipText(other.Text, 400), Level: other.Level, ID: other.ID, HostID: other.HostID})
	}
	for _, change := range changes {
		if change.CreatedAt.Before(from) || change.CreatedAt.After(event.FirstAt) || !isChange(change, changes, readRoute) {
			continue
		}
		who := change.Username
		if who == "" {
			who = change.UserID
		}
		detail := strings.TrimSpace(strings.Join([]string{who, change.Target, change.Outcome}, " · "))
		title := change.Action
		if title == "api.v8.request" {
			title = change.Message
		}
		items = append(items, TimelineItem{At: change.CreatedAt, Kind: "change", Title: title, Detail: clipText(detail, 400), HostID: change.HostID})
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].At.Before(items[j].At) })
	return items
}

// isChange keeps the audit records that changed something on the host: a
// successful, named action that is not a read or a session record, or a
// gateway request that wrote (not GET, not one of the read-only POST routes)
// when no named action of the same person sits right next to it.
func isChange(change audit.Event, all []audit.Event, readRoute func(path, method string) bool) bool {
	if change.Outcome != "" && change.Outcome != "success" {
		return false
	}
	if change.Action == "api.v8.request" {
		method, path, _ := strings.Cut(change.Message, " ")
		path, _, _ = strings.Cut(path, " ")
		switch method {
		case "POST", "PUT", "PATCH", "DELETE":
		default:
			return false
		}
		if readRoute != nil && readRoute(path, method) {
			return false
		}
		for _, other := range all {
			if other.Action != "api.v8.request" && other.UserID == change.UserID && other.CreatedAt.Sub(change.CreatedAt).Abs() <= 10*time.Second {
				return false
			}
		}
		return true
	}
	if audit.IsNoise(change.Action) {
		return false
	}
	action := strings.ToLower(change.Action)
	if strings.HasPrefix(action, "auth.") || strings.Contains(action, ".session.") {
		return false
	}
	for _, word := range []string{".read", ".list", ".view", ".get", ".status", ".query", ".preview", ".download", ".search", ".test", ".scan", ".check", ".inspect", ".logs"} {
		if strings.HasSuffix(action, word) || strings.Contains(action, word+".") || strings.Contains(action, word+"_") {
			return false
		}
	}
	return true
}

func clipText(value string, limit int) string {
	if len([]rune(value)) <= limit {
		return value
	}
	return string([]rune(value)[:limit]) + "…"
}

// EventContext is the timeline of one alert.
func (h *AlertCenterHandler) EventContext(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	event, err := h.Hub.Get(c.Request.Context(), c.Param("eventId"))
	allowed := h.visible(actor)
	if err != nil || !canSee(allowed, event) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "alert not found"})
		return
	}
	ctx := c.Request.Context()
	filter := alerthub.Filter{HostID: event.HostID, Limit: 300}
	if event.HostID == "" {
		filter.Source = event.Source
	}
	others, _, _ := h.Hub.List(ctx, filter)
	visibleOthers := []alerthub.Event{}
	for _, other := range others {
		if canSee(allowed, other) {
			visibleOthers = append(visibleOthers, other)
		}
	}
	changes := []audit.Event{}
	// The audit log is for administrators; others see the alerts only.
	if h.Audit != nil && actor.Role == "admin" {
		changes, _ = h.Audit.List(ctx, audit.Filter{HostID: event.HostID, Since: event.FirstAt.Add(-correlationWindow), Until: event.FirstAt, Limit: 200})
	}
	timeline := Correlate(event, visibleOthers, changes, h.ReadRoute)
	// Hardware and software changes on the host shortly before it are likely causes.
	if h.Inventory != nil && event.HostID != "" {
		if assets, err := h.Inventory.Changes(ctx, event.HostID, 300); err == nil {
			timeline = append(timeline, assetItems(assets, event.FirstAt.Add(-correlationWindow), event.FirstAt, event.HostID)...)
			sort.SliceStable(timeline, func(i, j int) bool { return timeline[i].At.Before(timeline[j].At) })
		}
	}
	counts := map[string]int{}
	for _, item := range timeline {
		counts[item.Kind]++
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "event": event, "timeline": timeline, "related": counts["related"], "changes": counts["change"]})
}

// limitedMarker is printed first when the account running the command can
// only see its own journal (an Agent installed before it joined the
// systemd-journal group).
const limitedMarker = "__SP_JOURNAL_LIMITED__"

// logClusterCommand reads error-level journal lines, or error lines of the
// classic syslog files on hosts without a readable journal.
func logClusterCommand(hours int) string {
	since := strconv.Itoa(hours)
	return `[ "$(id -u)" = 0 ] || id -nG 2>/dev/null | grep -qwE 'systemd-journal|adm|wheel' || echo ` + limitedMarker + `; if command -v journalctl >/dev/null 2>&1 && journalctl -q -n 1 >/dev/null 2>&1; then journalctl -q -p err --since "-` + since + `h" --no-pager -o short-iso -n 5000 2>/dev/null; else for f in /var/log/syslog /var/log/messages; do [ -r "$f" ] && tail -n 20000 "$f" | grep -iE "error|fail|fatal|crit|panic" | tail -n 5000; done; fi`
}

// LogClusters groups a host's recent error log lines by message.
func (h *AlertCenterHandler) LogClusters(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	hostID := strings.TrimSpace(c.Query("hostId"))
	hours, _ := strconv.Atoi(c.Query("hours"))
	if hours <= 0 || hours > 168 {
		hours = 24
	}
	if h.Exec == nil || h.Hosts == nil || hostID == "" {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "log analysis is unavailable"})
		return
	}
	var host hosts.Host
	items, _ := h.Hosts.AccessibleHosts(actor)
	for _, item := range items {
		if item.ID == hostID {
			host = item
		}
	}
	if host.ID == "" {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "host not found"})
		return
	}
	if hostexec.IsWindows(host.OS) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "error log analysis supports Linux hosts"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 90*time.Second)
	defer cancel()
	result, err := h.Exec(ctx, actor, hostID, logClusterCommand(hours), 60*time.Second)
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, hosts.ErrDenied) {
			status = http.StatusForbidden
		}
		c.JSON(status, gin.H{"success": false, "message": err.Error()})
		return
	}
	output, limited := strings.CutPrefix(result.Output, limitedMarker+"\n")
	lines := strings.Split(output, "\n")
	clusters := logcluster.Group(lines, 50)
	total := 0
	for _, cluster := range clusters {
		total += cluster.Count
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "hours": hours, "lines": total, "clusters": clusters, "limited": limited})
}
