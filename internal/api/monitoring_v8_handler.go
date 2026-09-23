package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerts"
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
	Alerts        *alerts.Service
}

func RegisterMonitoringV8Routes(group *gin.RouterGroup, handler *MonitoringV8Handler) {
	group.GET("/monitoring/status", handler.Status)
	group.GET("/monitoring/prometheus/status", handler.PrometheusStatus)
	group.GET("/monitoring/current", handler.Current)
	group.GET("/monitoring/range", handler.Range)
	group.GET("/monitoring/overview", handler.Overview)
	group.GET("/monitoring/alerts", handler.AlertsList)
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
	sample, err := h.Monitor.Collect(c.Request.Context(), actor, hostID)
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

type monitoringQuality struct {
	Status     string
	SampleTime *time.Time
	Source     string
	NoData     bool
	Stale      bool
	ErrorCode  string
}

func monitoringDataQuality(sample monitoring.Sample, prometheusState string, now time.Time) monitoringQuality {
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
	if strings.EqualFold(prometheusState, string(monitoring.PrometheusNotConfigured)) || strings.EqualFold(prometheusState, string(monitoring.PrometheusStarting)) {
		quality.Status, quality.ErrorCode = "MONITORING_PENDING", "PROMETHEUS_NOT_READY"
	}
	if strings.EqualFold(prometheusState, string(monitoring.PrometheusDegraded)) || strings.EqualFold(prometheusState, string(monitoring.PrometheusError)) {
		quality.Status, quality.ErrorCode = "DEGRADED", "PROMETHEUS_UNAVAILABLE"
	}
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
