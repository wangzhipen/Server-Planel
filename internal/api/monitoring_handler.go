package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/alerts"
	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	"github.com/gin-gonic/gin"
)

type MonitoringHandler struct {
	Observability *monitoring.ObservabilityService
	Deployment    *monitoring.MonitoringDeploymentService
	Settings      *monitoring.MonitoringSettingsService
	Alerts        *alerts.Service
	Audit         audit.Recorder
	Readers       MonitoringSummaryReaders
}

type MonitoringSummaryReaders struct {
	Applications func(context.Context, hosts.User) map[string]int
	Backups      func(context.Context, hosts.User) map[string]int
	Deployments  func(context.Context, hosts.User) map[string]int
}

func NewMonitoringHandler(observability *monitoring.ObservabilityService, deployment *monitoring.MonitoringDeploymentService, settings *monitoring.MonitoringSettingsService, alertService *alerts.Service, readers MonitoringSummaryReaders) *MonitoringHandler {
	return &MonitoringHandler{Observability: observability, Deployment: deployment, Settings: settings, Alerts: alertService, Readers: readers}
}

func RegisterMonitoringRoutes(group *gin.RouterGroup, handler *MonitoringHandler) {
	group.GET(generated.GinPath("monitoring.summary"), handler.Summary)
	group.GET(generated.GinPath("monitoring.host.detail"), handler.Host)
	group.GET(generated.GinPath("monitoring.host.trends"), handler.Trends)
	group.POST(generated.GinPath("monitoring.host.preflight"), handler.Preflight)
	group.POST(generated.GinPath("monitoring.host.enable"), handler.Enable)
	group.POST(generated.GinPath("monitoring.host.disable"), handler.Disable)
	group.GET(generated.GinPath("monitoring.settings"), handler.GetSettings)
	group.PATCH(generated.GinPath("monitoring.settings.update"), handler.UpdateSettings)
}

func (h *MonitoringHandler) Summary(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.Observability == nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "availability": monitoring.Availability{State: "unavailable", Reason: "observability service is not configured"}, "hosts": gin.H{"total": 0, "online": 0, "offline": 0, "items": []any{}}, "metrics": gin.H{}, "prometheus": monitoring.Availability{State: "not_enabled"}, "grafana": monitoring.Availability{State: "not_enabled"}, "alerts": gin.H{}, "applications": gin.H{}, "backups": gin.H{}, "deployments": gin.H{}})
		return
	}
	result, err := h.Observability.Summary(c.Request.Context(), actor)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "monitoring summary unavailable"})
		return
	}
	if h.Alerts != nil {
		result.Alerts = map[string]int{}
		for _, state := range []string{"pending", "firing", "resolved"} {
			_, total, listErr := h.Alerts.List(c.Request.Context(), actor, alerts.Filter{State: state, Limit: 1})
			if listErr == nil {
				result.Alerts[state] = total
			}
		}
	}
	if h.Readers.Applications != nil {
		result.Applications = h.Readers.Applications(c.Request.Context(), actor)
	}
	if h.Readers.Backups != nil {
		result.Backups = h.Readers.Backups(c.Request.Context(), actor)
	}
	if h.Readers.Deployments != nil {
		result.Deployments = h.Readers.Deployments(c.Request.Context(), actor)
	}
	c.JSON(http.StatusOK, result)
}

func (h *MonitoringHandler) Host(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.Observability == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "monitoring unavailable"})
		return
	}
	result, err := h.Observability.Host(c.Request.Context(), actor, c.Param("hostId"))
	if err != nil {
		writeMonitoringError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "host": result})
}

func (h *MonitoringHandler) Trends(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.Observability == nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "hostId": c.Param("hostId"), "range": "1h", "availability": monitoring.Availability{State: "unavailable"}, "points": []any{}})
		return
	}
	result, err := h.Observability.Trends(c.Request.Context(), actor, c.Param("hostId"), c.Query("range"))
	if err != nil {
		writeMonitoringError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

func (h *MonitoringHandler) Preflight(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.Deployment == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "monitoring deployment unavailable"})
		return
	}
	var input generated.V8MonitoringPreflightRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid monitoring preflight request"})
		return
	}
	result, err := h.Deployment.Preflight(c.Request.Context(), actor, c.Param("hostId"), monitoring.PreflightOptions{Port: input.Port, Mode: monitoring.CollectionMode(input.Mode), EnableCAdvisor: input.EnableCAdvisor})
	if err != nil {
		writeMonitoringError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "ready": result.Ready, "status": result.Status, "hostId": result.HostID, "checks": result.Checks, "warnings": result.Warnings, "reason": result.Reason})
}

func (h *MonitoringHandler) Enable(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.Deployment == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "monitoring deployment unavailable"})
		return
	}
	var input generated.V8MonitoringEnableRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid monitoring enable request"})
		return
	}
	status, err := h.Deployment.Enable(c.Request.Context(), actor, c.Param("hostId"), monitoring.Component(strings.TrimSpace(input.Component)), monitoring.PreflightOptions{Port: input.Port, Mode: monitoring.CollectionMode(input.Mode), EnableCAdvisor: input.EnableCAdvisor})
	if err != nil {
		writeMonitoringError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, statusResponse(status))
}

func (h *MonitoringHandler) Disable(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.Deployment == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "monitoring deployment unavailable"})
		return
	}
	var input generated.V8MonitoringComponentRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid monitoring disable request"})
		return
	}
	status, err := h.Deployment.Disable(c.Request.Context(), actor, c.Param("hostId"), monitoring.Component(strings.TrimSpace(input.Component)))
	if err != nil {
		writeMonitoringError(c, err)
		return
	}
	c.JSON(http.StatusOK, statusResponse(status))
}

func (h *MonitoringHandler) GetSettings(c *gin.Context) {
	if h == nil || h.Settings == nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "settings": monitoring.DefaultSettings})
		return
	}
	value, err := h.Settings.Get(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "monitoring settings unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": value})
}

func (h *MonitoringHandler) UpdateSettings(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.Settings == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "monitoring settings unavailable"})
		return
	}
	if actor.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "administrator permission required"})
		return
	}
	var input generated.V8MonitoringSettings
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid monitoring settings"})
		return
	}
	current, err := h.Settings.Get(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "monitoring settings unavailable"})
		return
	}
	value, err := h.Settings.Save(c.Request.Context(), monitoring.Settings{Enabled: input.Enabled, RetentionDays: input.RetentionDays, PrometheusURL: current.PrometheusURL, GrafanaEnabled: input.GrafanaEnabled, GrafanaURL: input.GrafanaURL, CollectionMode: monitoring.CollectionMode(input.CollectionMode)})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid monitoring settings"})
		return
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "monitoring.settings.update", Outcome: "success", Message: "monitoring settings updated"})
	if input.GrafanaEnabled != current.GrafanaEnabled {
		action := "grafana.disable"
		if input.GrafanaEnabled {
			action = "grafana.enable"
		}
		audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: action, Outcome: "success", Message: "Grafana setting updated"})
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": value})
}

func statusResponse(status monitoring.ComponentStatus) gin.H {
	return gin.H{"success": true, "hostId": status.HostID, "component": status.Component, "state": status.State, "taskId": status.TaskID, "reason": status.Reason}
}
func writeMonitoringError(c *gin.Context, err error) {
	if errors.Is(err, hosts.ErrDenied) {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
		return
	}
	if strings.Contains(strings.ToLower(err.Error()), "invalid") || strings.Contains(strings.ToLower(err.Error()), "unsupported") {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid monitoring request"})
		return
	}
	c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "monitoring service unavailable"})
}
