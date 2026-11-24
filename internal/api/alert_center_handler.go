package api

import (
	"context"
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/inventory"
	"github.com/dapenginfo/server-panel-v4/internal/logctx"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/aiauto"
	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/alerts"
	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/insight"
	"github.com/dapenginfo/server-panel-v4/internal/remedy"
	"github.com/gin-gonic/gin"
)

// AlertCenterHandler serves the one alert list (every source), silences
// and maintenance windows, and the host metric rules.
type AlertCenterHandler struct {
	Hub    *alerthub.Hub
	Alerts *alerts.Service
	Hosts  interface {
		AccessibleHosts(hosts.User) ([]hosts.Host, error)
	}
	Insight *insight.Analyzer
	// Audit supplies the changes before an alert; Exec reads a host's logs.
	Audit *audit.Service
	Exec  func(ctx context.Context, user hosts.User, hostID, command string, timeout time.Duration) (hostexec.Result, error)
	// ReadRoute tells the gateway's read-only routes (searches and queries
	// sent as POST) from changes, for the timeline's change entries.
	ReadRoute func(path, method string) bool
	// Remedies suggests fixes for an alert and runs them.
	Remedies *remedy.Service
	// Impact lists what depends on a host.
	Impact func(ctx context.Context, user hosts.User, hostID, address string) []ImpactItem
	// Inventory supplies what changed on a host's hardware and software.
	Inventory *inventory.Service
	// Rollup and TopHistory supply the metrics and busiest processes
	// around an alert for its root cause evidence.
	Rollup     *monitoring.Rollup
	TopHistory *monitoring.TopHistory
	// P95 reads a metric's 95th percentile for the noisiest-rules check.
	P95 P95
	// Postmortems writes and keeps the AI postmortem of an alert.
	Postmortems *aiauto.Service
	// Launches lists what blueprints delivered on a host (design B), for
	// its story line.
	Launches func(ctx context.Context, hostID string, since, until time.Time) []TimelineItem
}

func RegisterAlertCenterRoutes(group *gin.RouterGroup, handler *AlertCenterHandler) {
	group.GET(generated.GinPath("alerts.center.events"), handler.Events)
	group.POST(generated.GinPath("alerts.center.event.ack"), handler.Acknowledge)
	group.POST(generated.GinPath("alerts.center.event.close"), handler.Close)
	group.GET(generated.GinPath("alerts.center.silences"), handler.Silences)
	group.POST(generated.GinPath("alerts.center.silence.save"), handler.SaveSilence)
	group.DELETE(generated.GinPath("alerts.center.silence.delete"), handler.DeleteSilence)
	group.GET(generated.GinPath("alerts.center.rules"), handler.Rules)
	group.POST(generated.GinPath("alerts.center.rule.save"), handler.SaveRule)
	group.DELETE(generated.GinPath("alerts.center.rule.delete"), handler.DeleteRule)
	group.GET(generated.GinPath("alerts.center.insights"), handler.Insights)
	group.GET(generated.GinPath("alerts.center.event.context"), handler.EventContext)
	group.GET(generated.GinPath("alerts.center.event.evidence"), handler.EventEvidence)
	group.GET(generated.GinPath("alerts.center.log.clusters"), handler.LogClusters)
	group.GET(generated.GinPath("alerts.center.event.remedy"), handler.Remedy)
	group.POST(generated.GinPath("alerts.center.event.remediate"), handler.Remediate)
	group.GET(generated.GinPath("alerts.center.event.postmortem"), handler.Postmortem)
	group.POST(generated.GinPath("alerts.center.event.postmortem.write"), handler.WritePostmortem)
	group.POST(generated.GinPath("alerts.center.maintenance.start"), handler.StartMaintenance)
	group.GET(generated.GinPath("alerts.center.noise"), handler.Noise)
	group.GET(generated.GinPath("alerts.center.stats"), handler.Stats)
	group.GET(generated.GinPath("alerts.center.host.timeline"), handler.HostTimeline)
	group.GET(generated.GinPath("alerts.center.host.impact"), handler.HostImpact)
	group.GET(generated.GinPath("alerts.center.capacity"), handler.Capacity)
	group.POST(generated.GinPath("alerts.center.events.ackAll"), handler.AcknowledgeAll)
	group.DELETE(generated.GinPath("alerts.center.maintenance.end"), handler.EndMaintenance)
	group.GET("/alert-center/policies", handler.Policies)
	group.PUT("/alert-center/policies", handler.SavePolicies)
	group.POST("/alert-center/policies/rotate-token", handler.RotateInboundToken)
}

// Insights is the last disk forecast and anomaly check of the hosts the
// actor may see.
func (h *AlertCenterHandler) Insights(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	items := []insight.HostInsight{}
	if h.Insight != nil {
		items = h.Insight.Results(h.visible(actor))
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "items": items})
}

// Stats is how the alerts of the last days went: response times, the
// alerts that keep coming back and the hosts with the most.
func (h *AlertCenterHandler) Stats(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	days, _ := strconv.Atoi(c.DefaultQuery("days", "30"))
	if days != 7 && days != 30 && days != 90 {
		days = 30
	}
	since := time.Now().AddDate(0, 0, -days)
	c.JSON(http.StatusOK, gin.H{"success": true, "days": days, "stats": h.Hub.Stats(c.Request.Context(), since, h.visible(actor), time.Local)})
}

// Capacity is the 30-day capacity review of the hosts the actor may see.
func (h *AlertCenterHandler) Capacity(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	items := []insight.Capacity{}
	if h.Insight != nil {
		items = h.Insight.Capacity(c.Request.Context(), h.visible(actor))
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "items": items})
}

// visible reports which hosts the actor may see alerts of; nil means all
// (administrators). Alerts without a host are visible to everyone signed in.
func (h *AlertCenterHandler) visible(actor hosts.User) map[string]bool {
	if actor.Role == "admin" || h.Hosts == nil {
		return nil
	}
	allowed := map[string]bool{}
	items, _ := h.Hosts.AccessibleHosts(actor)
	for _, item := range items {
		allowed[item.ID] = true
	}
	return allowed
}

func canSee(allowed map[string]bool, event alerthub.Event) bool {
	return allowed == nil || event.HostID == "" || allowed[event.HostID]
}

func (h *AlertCenterHandler) canOperate(actor hosts.User, event alerthub.Event) bool {
	if actor.Role == "admin" {
		return true
	}
	if event.HostID == "" {
		return false
	}
	if h.Hosts == nil {
		return false
	}
	return hosts.RequireLevel(h.Hosts, actor, event.HostID, hosts.LevelOperate) == nil
}

func (h *AlertCenterHandler) Events(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	if limit > 500 {
		limit = 500
	}
	offset, _ := strconv.Atoi(c.Query("offset"))
	if offset < 0 {
		offset = 0
	}
	filter := alerthub.Filter{Source: c.Query("source"), State: c.Query("state"), Level: c.Query("level"), HostID: c.Query("hostId"), Query: c.Query("q"), IncidentID: c.Query("incidentId"), TopLevel: c.Query("topLevel") == "1", Limit: limit, Offset: offset}
	allowed := h.visible(actor)
	var events []alerthub.Event
	var total int
	var err error
	if allowed == nil {
		events, total, err = h.Hub.List(c.Request.Context(), filter)
	} else {
		// A limited user's page is filtered after reading; read a wider
		// window so a page is still full.
		wide := filter
		wide.Limit, wide.Offset = 500, 0
		var all []alerthub.Event
		all, _, err = h.Hub.List(c.Request.Context(), wide)
		for _, event := range all {
			if canSee(allowed, event) {
				events = append(events, event)
			}
		}
		total = len(events)
		pageLimit := filter.Limit
		if pageLimit <= 0 {
			pageLimit = 100
		}
		start := min(filter.Offset, len(events))
		events = events[start:min(len(events), start+pageLimit)]
	}
	if err != nil {
		logctx.Error(c.Request.Context(), "alert center list failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "告警列表暂时不可用"})
		return
	}
	if events == nil {
		events = []alerthub.Event{}
	}
	// An incident carries its alerts, so the list can show them under it.
	for index := range events {
		if events[index].Source != alerthub.SourceIncident {
			continue
		}
		for _, member := range h.Hub.Members(c.Request.Context(), events[index].ID) {
			if canSee(allowed, member) {
				events[index].Members = append(events[index].Members, member)
			}
		}
	}
	summary := h.Hub.Summary(c.Request.Context())
	if allowed != nil {
		summary = summarizeVisibleEvents(events)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "events": events, "total": total, "summary": summary})
}

func summarizeVisibleEvents(events []alerthub.Event) alerthub.Summary {
	out := alerthub.Summary{BySource: map[string]int{}}
	for _, ev := range events {
		if ev.State != alerthub.Firing {
			continue
		}
		out.Firing++
		if ev.Source != "" {
			out.BySource[ev.Source]++
		}
		switch ev.Level {
		case alerthub.Critical:
			out.Critical++
		case alerthub.Warning:
			out.Warning++
		}
		if ev.AckBy == "" {
			out.Unacknowledged++
		}
		if ev.Silenced != "" {
			out.Silenced++
		}
	}
	return out
}

func (h *AlertCenterHandler) event(c *gin.Context, actor hosts.User) (alerthub.Event, bool) {
	id := strings.TrimSpace(c.Param("eventId"))
	if id != "" {
		if item, err := h.Hub.Get(c.Request.Context(), id); err == nil {
			if canSee(h.visible(actor), item) {
				return item, true
			}
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "告警不存在"})
			return alerthub.Event{}, false
		}
	}
	c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "告警不存在"})
	return alerthub.Event{}, false
}

func (h *AlertCenterHandler) Acknowledge(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	item, ok := h.event(c, actor)
	if !ok {
		return
	}
	if !h.canOperate(actor, item) {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "alert operation denied"})
		return
	}
	event, err := h.Hub.Acknowledge(c.Request.Context(), c.Param("eventId"), actor.ID)
	if err != nil {
		writeAlertHubError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "event": event})
}

func (h *AlertCenterHandler) Close(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	item, ok := h.event(c, actor)
	if !ok {
		return
	}
	if !h.canOperate(actor, item) {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "alert operation denied"})
		return
	}
	event, err := h.Hub.Close(c.Request.Context(), c.Param("eventId"))
	if err != nil {
		writeAlertHubError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "event": event})
}

func (h *AlertCenterHandler) Silences(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	items, err := h.Hub.Silences(c.Request.Context())
	if err != nil {
		writeAlertHubError(c, err)
		return
	}
	if allowed := h.visible(actor); allowed != nil {
		filtered := make([]alerthub.Silence, 0, len(items))
		for _, item := range items {
			if len(item.HostIDs) == 0 {
				filtered = append(filtered, item)
				continue
			}
			visibleHosts := make([]string, 0, len(item.HostIDs))
			for _, hostID := range item.HostIDs {
				if allowed[hostID] {
					visibleHosts = append(visibleHosts, hostID)
				}
			}
			if len(visibleHosts) > 0 {
				item.HostIDs = visibleHosts
				filtered = append(filtered, item)
			}
		}
		items = filtered
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "silences": items})
}

func (h *AlertCenterHandler) SaveSilence(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input alerthub.Silence
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "静默参数无效"})
		return
	}
	silence, err := h.Hub.SaveSilence(c.Request.Context(), input, actor.ID)
	if err != nil {
		writeAlertHubError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "silence": silence})
}

func (h *AlertCenterHandler) DeleteSilence(c *gin.Context) {
	if _, ok := actorFromContext(c); !ok {
		return
	}
	if err := h.Hub.DeleteSilence(c.Request.Context(), c.Param("silenceId")); err != nil {
		writeAlertHubError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

type ruleView struct {
	ID                      string    `json:"id"`
	Name                    string    `json:"name"`
	HostID                  string    `json:"hostId"`
	Metric                  string    `json:"metric"`
	Operator                string    `json:"operator"`
	Threshold               float64   `json:"threshold"`
	Severity                string    `json:"severity"`
	DurationSeconds         int       `json:"durationSeconds"`
	RecoveryDurationSeconds int       `json:"recoveryDurationSeconds"`
	CooldownSeconds         int       `json:"cooldownSeconds"`
	ChannelID               string    `json:"channelId"`
	Enabled                 bool      `json:"enabled"`
	CreatedAt               time.Time `json:"createdAt"`
	UpdatedAt               time.Time `json:"updatedAt"`
}

func viewRule(rule alerts.Rule) ruleView {
	return ruleView{ID: rule.ID, Name: rule.Name, HostID: rule.HostID, Metric: rule.Metric, Operator: rule.Operator, Threshold: rule.Threshold, Severity: rule.Severity, DurationSeconds: rule.DurationSeconds, RecoveryDurationSeconds: rule.RecoveryDurationSeconds, CooldownSeconds: rule.CooldownSeconds, ChannelID: rule.ChannelID, Enabled: rule.Enabled, CreatedAt: rule.CreatedAt, UpdatedAt: rule.UpdatedAt}
}

func (h *AlertCenterHandler) Rules(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h.Alerts == nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "rules": []ruleView{}})
		return
	}
	rules, err := h.Alerts.ListRules(c.Request.Context(), actor, c.Query("hostId"))
	if err != nil {
		writeAlertRuleError(c, err)
		return
	}
	views := make([]ruleView, 0, len(rules))
	for _, rule := range rules {
		views = append(views, viewRule(rule))
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "rules": views})
}

func (h *AlertCenterHandler) SaveRule(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input ruleView
	if err := c.ShouldBindJSON(&input); err != nil || h.Alerts == nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "告警规则参数无效"})
		return
	}
	request := alerts.RuleInput{Name: input.Name, HostID: input.HostID, Metric: input.Metric, Operator: input.Operator, Threshold: input.Threshold, Severity: input.Severity, DurationSeconds: input.DurationSeconds, RecoveryDurationSeconds: input.RecoveryDurationSeconds, CooldownSeconds: input.CooldownSeconds, ChannelID: strings.TrimSpace(input.ChannelID), Enabled: input.Enabled}
	var rule alerts.Rule
	var err error
	if strings.TrimSpace(input.ID) != "" {
		rule, err = h.Alerts.UpdateRule(c.Request.Context(), actor, input.ID, request)
	} else {
		rule, err = h.Alerts.CreateRule(c.Request.Context(), actor, request)
	}
	if err != nil {
		writeAlertRuleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "rule": viewRule(rule)})
}

func (h *AlertCenterHandler) DeleteRule(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h.Alerts == nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "告警规则不存在"})
		return
	}
	if err := h.Alerts.DeleteRule(c.Request.Context(), actor, c.Param("ruleId")); err != nil {
		writeAlertRuleError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func writeAlertHubError(c *gin.Context, err error) {
	attachCause(c, err)
	switch {
	case errors.Is(err, alerthub.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, alerthub.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "不存在或已删除"})
	default:
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "告警中心暂时不可用"})
	}
}

func writeAlertRuleError(c *gin.Context, err error) {
	attachCause(c, err)
	switch {
	case errors.Is(err, hosts.ErrDenied):
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "没有这台主机的权限"})
	case errors.Is(err, alerts.ErrInvalidRule):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "规则无效：请检查名称、主机、指标、比较方式、阈值和级别"})
	case errors.Is(err, alerts.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "告警规则不存在"})
	default:
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "告警规则暂时不可用"})
	}
}
