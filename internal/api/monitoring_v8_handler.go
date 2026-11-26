package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerts"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	"github.com/gin-gonic/gin"
)

// MonitoringV8Handler exposes the Prometheus-native monitoring projection.
// Collection and authorization remain in the domain services; this handler
// only translates the typed V8 transport.
type MonitoringV8Handler struct {
	Access interface {
		AuthorizeHost(hosts.User, string) (hosts.Host, error)
	}
	Monitor interface {
		Collect(context.Context, hosts.User, string) (monitoring.Sample, error)
	}
	History interface {
		History(context.Context, string, string) ([]monitoring.HistoryPoint, error)
	}
	Observability *monitoring.ObservabilityService
	Prometheus    *monitoring.PrometheusManager
	TopHistory    *monitoring.TopHistory
	Rollup        *monitoring.Rollup
	Alerts        *alerts.Service
	Audit         audit.Recorder
}

func RegisterMonitoringV8Routes(group *gin.RouterGroup, handler *MonitoringV8Handler) {
	group.GET("/monitoring/status", handler.Status)
	group.GET("/monitoring/prometheus/status", handler.PrometheusStatus)
	group.GET("/monitoring/current", handler.Current)
	group.GET("/monitoring/range", handler.Range)
	group.GET("/monitoring/panels", handler.Panels)
	group.GET("/monitoring/panel", handler.PanelData)
	group.GET("/monitoring/panel/baseline", handler.PanelBaseline)
	group.GET("/monitoring/compare", handler.Compare)
	group.GET("/monitoring/top", handler.Top)
	group.GET("/monitoring/longterm", handler.LongTerm)
	group.GET("/monitoring/grafana", handler.GrafanaDashboard)
	group.GET("/monitoring/overview", handler.Overview)
	group.GET("/monitoring/alerts", handler.AlertsList)
	group.PUT("/monitoring/hosts/:hostId/plan", handler.SaveHostPlan)
}

func (h *MonitoringV8Handler) Status(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	status := monitoring.PrometheusStatus{Mode: monitoring.PrometheusManaged, State: monitoring.PrometheusNotConfigured}
	if h != nil && h.Prometheus != nil {
		status = h.Prometheus.Status(c.Request.Context())
	}
	// Status is deliberately safe for all authenticated users and never
	// includes the configured endpoint credentials.
	_ = actor
	c.JSON(http.StatusOK, gin.H{"success": true, "prometheus": status})
}

func (h *MonitoringV8Handler) PrometheusStatus(c *gin.Context) { h.Status(c) }

func (h *MonitoringV8Handler) Current(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || h == nil || h.Monitor == nil {
		return
	}
	hostID := strings.TrimSpace(c.Query("hostId"))
	if err := h.authorize(actor, hostID); err != nil {
		writeMonitoringError(c, err)
		return
	}
	ctx := c.Request.Context()
	if c.Query("live") == "1" {
		ctx = monitoring.WithLive(ctx)
	}
	sample, err := h.Monitor.Collect(ctx, actor, hostID)
	if err != nil {
		writeMonitoringError(c, err)
		return
	}
	state := string(monitoring.PrometheusNotConfigured)
	if h.Prometheus != nil {
		state = string(h.Prometheus.Status(c.Request.Context()).State)
	}
	quality := monitoringDataQuality(sample, state, time.Now().UTC())
	sampleTime := ""
	if quality.SampleTime != nil {
		sampleTime = quality.SampleTime.Format(time.RFC3339)
	}
	monitoringState := state
	if quality.ErrorCode == "AGENT_OFFLINE" {
		monitoringState = "OFFLINE"
	}
	// Keep the historical `sample` field for generated clients while exposing
	// a typed data-quality envelope. Consumers can distinguish no-data and
	// stale values without using `value == 0` as a sentinel.
	c.JSON(http.StatusOK, gin.H{
		"success": true, "hostId": hostID, "sample": monitoringCurrentSample(sample, quality), "data": monitoringCurrentSample(sample, quality),
		"monitoringState": monitoringState, "status": quality.Status, "sampleTime": sampleTime,
		"source": quality.Source, "noData": quality.NoData, "stale": quality.Stale,
		"errorCode": quality.ErrorCode,
	})
}

func (h *MonitoringV8Handler) Range(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || h == nil {
		return
	}
	hostID := strings.TrimSpace(c.Query("hostId"))
	if err := h.authorize(actor, hostID); err != nil {
		writeMonitoringError(c, err)
		return
	}
	rawRange := strings.TrimSpace(c.Query("range"))
	if rawRange == "" {
		rawRange = "1h"
	}
	if h.Observability != nil {
		trends, err := h.Observability.Trends(c.Request.Context(), actor, hostID, rawRange)
		if err != nil {
			writeMonitoringError(c, err)
			return
		}
		noData := len(trends.Points) == 0
		status := strings.ToUpper(trends.Availability.State)
		c.JSON(http.StatusOK, gin.H{"success": true, "hostId": hostID, "range": trends.Range, "points": trends.Points, "data": trends.Points, "monitoringState": trends.Availability.State, "status": status, "source": "prometheus", "noData": noData, "stale": trends.Availability.State == "stale", "errorCode": monitoringTrendErrorCode(trends.Availability.State)})
		return
	}
	if h.History == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "monitoring history unavailable"})
		return
	}
	points, err := h.History.History(c.Request.Context(), hostID, rawRange)
	if err != nil {
		writeMonitoringError(c, err)
		return
	}
	noData := len(points) == 0
	c.JSON(http.StatusOK, gin.H{"success": true, "hostId": hostID, "range": monitoring.ParseHistoryRange(rawRange).Name, "points": points, "data": points, "monitoringState": string(monitoring.PrometheusRunning), "status": "AVAILABLE", "source": "prometheus", "noData": noData, "stale": false, "errorCode": map[bool]string{true: "MONITORING_NO_DATA", false: ""}[noData]})
}

// Panels lists the dashboards' sections and panels.
func (h *MonitoringV8Handler) Panels(c *gin.Context) {
	if _, ok := actorFromContext(c); !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "sections": monitoring.PanelSections()})
}

// PanelData reads one catalog panel of one host over a window in unix seconds.
func (h *MonitoringV8Handler) PanelData(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || h == nil {
		return
	}
	hostID := strings.TrimSpace(c.Query("hostId"))
	if err := h.authorize(actor, hostID); err != nil {
		writeMonitoringError(c, err)
		return
	}
	from, fromErr := strconv.ParseInt(c.Query("from"), 10, 64)
	to, toErr := strconv.ParseInt(c.Query("to"), 10, 64)
	if fromErr != nil || toErr != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "INVALID_WINDOW", "message": "from and to must be unix seconds"})
		return
	}
	if h.Observability == nil || h.Observability.Prometheus == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "code": "MONITORING_UNAVAILABLE", "message": "monitoring history is unavailable"})
		return
	}
	panelName := c.Query("panel")
	cacheKey := fmt.Sprintf("panel:%s:%s:%d:%d", hostID, panelName, from/15, to/15)
	if h.Observability.Cache != nil {
		if raw, ok := h.Observability.Cache.GetTrend(cacheKey); ok {
			var cached monitoring.PanelData
			if json.Unmarshal(raw, &cached) == nil {
				c.JSON(http.StatusOK, gin.H{"success": true, "hostId": hostID, "panel": cached.Panel, "from": cached.From, "to": cached.To, "step": cached.Step, "series": cached.Series})
				return
			}
		}
	}
	data, err := h.Observability.Prometheus.QueryPanel(c.Request.Context(), panelName, hostID, time.Unix(from, 0), time.Unix(to, 0))
	if errors.Is(err, monitoring.ErrPrometheusUnavailable) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "code": "MONITORING_UNAVAILABLE", "message": "monitoring history is unavailable"})
		return
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "PANEL_QUERY_FAILED", "message": "the panel could not be read"})
		return
	}
	if h.Observability.Cache != nil {
		if raw, marshalErr := json.Marshal(data); marshalErr == nil {
			h.Observability.Cache.SetTrend(cacheKey, raw)
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "hostId": hostID, "panel": data.Panel, "from": data.From, "to": data.To, "step": data.Step, "series": data.Series})
}

// PanelBaseline reads how a panel's series usually behave, over the week
// before the end of the window, to mark unusual stretches on the chart.
func (h *MonitoringV8Handler) PanelBaseline(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || h == nil {
		return
	}
	hostID := strings.TrimSpace(c.Query("hostId"))
	if err := h.authorize(actor, hostID); err != nil {
		writeMonitoringError(c, err)
		return
	}
	at, err := strconv.ParseInt(c.Query("at"), 10, 64)
	if err != nil || at <= 0 {
		at = time.Now().Unix()
	}
	if h.Observability == nil || h.Observability.Prometheus == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "code": "MONITORING_UNAVAILABLE", "message": "monitoring history is unavailable"})
		return
	}
	panelName := c.Query("panel")
	cacheKey := fmt.Sprintf("panel-baseline:%s:%s:%d", hostID, panelName, at/60)
	if h.Observability.Cache != nil {
		if raw, ok := h.Observability.Cache.GetTrend(cacheKey); ok {
			c.JSON(http.StatusOK, gin.H{"success": true, "hostId": hostID, "panel": panelName, "baselines": json.RawMessage(raw)})
			return
		}
	}
	baselines, err := h.Observability.Prometheus.QueryPanelBaselines(c.Request.Context(), panelName, hostID, time.Unix(at, 0))
	if errors.Is(err, monitoring.ErrPrometheusUnavailable) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "code": "MONITORING_UNAVAILABLE", "message": "monitoring history is unavailable"})
		return
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "PANEL_QUERY_FAILED", "message": "the baseline could not be read"})
		return
	}
	if h.Observability.Cache != nil {
		if raw, marshalErr := json.Marshal(baselines); marshalErr == nil {
			h.Observability.Cache.SetTrend(cacheKey, raw)
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "hostId": hostID, "panel": panelName, "baselines": baselines})
}

// Top ranks a host's busiest processes or containers over a window.
func (h *MonitoringV8Handler) Top(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || h == nil {
		return
	}
	hostID := strings.TrimSpace(c.Query("hostId"))
	if err := h.authorize(actor, hostID); err != nil {
		writeMonitoringError(c, err)
		return
	}
	kind := c.DefaultQuery("kind", monitoring.TopProcess)
	if kind != monitoring.TopProcess && kind != monitoring.TopContainer {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "INVALID_KIND", "message": "kind must be process or container"})
		return
	}
	from, fromErr := strconv.ParseInt(c.Query("from"), 10, 64)
	to, toErr := strconv.ParseInt(c.Query("to"), 10, 64)
	if fromErr != nil || toErr != nil || to < from {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "INVALID_WINDOW", "message": "from and to must be unix seconds"})
		return
	}
	if h.TopHistory == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "code": "MONITORING_UNAVAILABLE", "message": "process history is unavailable"})
		return
	}
	// With a name: that process's history instead of the ranking.
	if name := strings.TrimSpace(c.Query("name")); name != "" {
		points, err := h.TopHistory.Trend(c.Request.Context(), hostID, kind, name, time.Unix(from, 0), time.Unix(to, 0))
		if err != nil {
			attachCause(c, err)
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "code": "TOP_QUERY_FAILED", "message": "the history could not be read"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "hostId": hostID, "kind": kind, "from": from, "to": to, "name": name, "points": points})
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	items, samples, err := h.TopHistory.Rank(c.Request.Context(), hostID, kind, time.Unix(from, 0), time.Unix(to, 0), c.Query("by"), limit)
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "code": "TOP_QUERY_FAILED", "message": "the history could not be read"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "hostId": hostID, "kind": kind, "from": from, "to": to, "samples": samples, "items": items})
}

// LongTerm reads the hourly rollup: up to a year, in about 180 points.
func (h *MonitoringV8Handler) LongTerm(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || h == nil {
		return
	}
	hostID := strings.TrimSpace(c.Query("hostId"))
	if err := h.authorize(actor, hostID); err != nil {
		writeMonitoringError(c, err)
		return
	}
	from, fromErr := strconv.ParseInt(c.Query("from"), 10, 64)
	to, toErr := strconv.ParseInt(c.Query("to"), 10, 64)
	if fromErr != nil || toErr != nil || to <= from {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "INVALID_WINDOW", "message": "from and to must be unix seconds"})
		return
	}
	if h.Rollup == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "code": "MONITORING_UNAVAILABLE", "message": "long-term history is unavailable"})
		return
	}
	step := (to - from) / 180
	step = max(3600, (step+3599)/3600*3600)
	series, err := h.Rollup.Series(c.Request.Context(), hostID, time.Unix(from, 0), time.Unix(to, 0), step)
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "code": "LONGTERM_QUERY_FAILED", "message": "the history could not be read"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "hostId": hostID, "from": from, "to": to, "step": step, "series": series})
}

// Compare draws one panel for several hosts on one chart.
func (h *MonitoringV8Handler) Compare(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || h == nil {
		return
	}
	hostIDs := []string{}
	for _, item := range strings.Split(c.Query("hosts"), ",") {
		if item = strings.TrimSpace(item); item != "" && !slices.Contains(hostIDs, item) {
			hostIDs = append(hostIDs, item)
		}
	}
	if len(hostIDs) == 0 || len(hostIDs) > monitoring.ComparePanelLimit {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "INVALID_HOSTS", "message": "choose 1 to 8 hosts"})
		return
	}
	for _, hostID := range hostIDs {
		if err := h.authorize(actor, hostID); err != nil {
			writeMonitoringError(c, err)
			return
		}
	}
	from, fromErr := strconv.ParseInt(c.Query("from"), 10, 64)
	to, toErr := strconv.ParseInt(c.Query("to"), 10, 64)
	if fromErr != nil || toErr != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "INVALID_WINDOW", "message": "from and to must be unix seconds"})
		return
	}
	if h.Observability == nil || h.Observability.Prometheus == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "code": "MONITORING_UNAVAILABLE", "message": "monitoring history is unavailable"})
		return
	}
	shape, series, err := h.Observability.Prometheus.QueryCompare(c.Request.Context(), c.Query("panel"), hostIDs, time.Unix(from, 0), time.Unix(to, 0))
	if errors.Is(err, monitoring.ErrPrometheusUnavailable) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "code": "MONITORING_UNAVAILABLE", "message": "monitoring history is unavailable"})
		return
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "PANEL_QUERY_FAILED", "message": "the panel could not be read"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "panel": shape.Panel, "from": shape.From, "to": shape.To, "step": shape.Step, "series": series})
}

// GrafanaDashboard downloads the dashboards in Grafana's import format.
func (h *MonitoringV8Handler) GrafanaDashboard(c *gin.Context) {
	if _, ok := actorFromContext(c); !ok {
		return
	}
	raw, err := monitoring.GrafanaDashboard()
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "the dashboard could not be built"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "dashboard": json.RawMessage(raw)})
}

type monitoringQuality struct {
	Status     string
	SampleTime *time.Time
	Source     string
	NoData     bool
	Stale      bool
	ErrorCode  string
}

func monitoringDataQuality(sample monitoring.Sample, _ string, now time.Time) monitoringQuality {
	quality := monitoringQuality{Status: "NO_DATA", Source: strings.TrimSpace(sample.Source), NoData: true, ErrorCode: "MONITORING_NO_DATA"}
	if sample.CapturedAt.IsZero() {
		return quality
	}
	captured := sample.CapturedAt.UTC()
	quality.SampleTime = &captured
	quality.NoData = false
	quality.Status = "AVAILABLE"
	quality.ErrorCode = ""
	if strings.EqualFold(strings.TrimSpace(sample.Source), "agent") && strings.EqualFold(strings.TrimSpace(sample.ConnectionStatus), "offline") {
		quality.Status, quality.Stale, quality.NoData, quality.ErrorCode = "DEGRADED", true, true, "AGENT_OFFLINE"
		return quality
	}
	if now.Sub(captured) > 5*time.Minute {
		quality.Status, quality.Stale, quality.ErrorCode = "STALE", true, "MONITORING_STALE"
	}
	// Current samples are collected directly over SSH or from the Agent. A
	// Prometheus outage affects historical queries and backend health, but does
	// not invalidate a fresh live sample already collected for this response.
	return quality
}

func monitoringCurrentSample(sample monitoring.Sample, quality monitoringQuality) any {
	if quality.ErrorCode == "AGENT_OFFLINE" {
		// Retain the source/liveness signal but never expose old metric values as
		// current telemetry after the Agent heartbeat has expired.
		return map[string]any{"source": sample.Source, "connectionStatus": sample.ConnectionStatus}
	}
	return sample
}

func monitoringTrendErrorCode(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "no_data":
		return "MONITORING_NO_DATA"
	case "unavailable":
		return "PROMETHEUS_UNAVAILABLE"
	default:
		return ""
	}
}

func (h *MonitoringV8Handler) Overview(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || h == nil || h.Observability == nil {
		if ok {
			c.JSON(http.StatusOK, gin.H{"success": true, "overview": map[string]any{"monitoringState": string(monitoring.PrometheusDegraded)}})
		}
		return
	}
	result, err := h.Observability.Summary(c.Request.Context(), actor)
	if err != nil {
		writeMonitoringError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "overview": result})
}

// SaveHostPlan stores the price, expiry and traffic allowance of a host.
func (h *MonitoringV8Handler) SaveHostPlan(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if actor.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return
	}
	if h == nil || h.Observability == nil || h.Observability.Plans == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "host plans are unavailable"})
		return
	}
	host, err := h.Observability.Hosts.AuthorizeHost(actor, c.Param("hostId"))
	if err != nil {
		writeMonitoringError(c, err)
		return
	}
	var input struct {
		monitoring.HostPlan
		TrafficUsedBytes *int64 `json:"trafficUsedBytes"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	plan, err := h.Observability.Plans.SavePlan(c.Request.Context(), host.ID, input.HostPlan, input.TrafficUsedBytes)
	if errors.Is(err, monitoring.ErrInvalidPlan) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err != nil {
		writeMonitoringError(c, err)
		return
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "monitoring.host.plan", HostID: host.ID, Target: host.Name, Outcome: "success"})
	c.JSON(http.StatusOK, gin.H{"success": true, "plan": plan})
}

func (h *MonitoringV8Handler) AlertsList(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || h == nil || h.Alerts == nil {
		if ok {
			c.JSON(http.StatusOK, gin.H{"success": true, "alerts": []any{}})
		}
		return
	}
	hostID := strings.TrimSpace(c.Query("hostId"))
	state := strings.TrimSpace(c.Query("state"))
	items, _, err := h.Alerts.List(c.Request.Context(), actor, alerts.Filter{HostID: hostID, State: state, Limit: 100})
	if err != nil {
		writeMonitoringError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "alerts": items})
}

func (h *MonitoringV8Handler) authorize(actor hosts.User, hostID string) error {
	if h == nil || h.Access == nil || hostID == "" {
		return hosts.ErrDenied
	}
	_, err := h.Access.AuthorizeHost(actor, hostID)
	return err
}
