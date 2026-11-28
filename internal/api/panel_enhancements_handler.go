package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	"github.com/dapenginfo/server-panel-v4/internal/database"
	"github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/hoststorage"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	"github.com/dapenginfo/server-panel-v4/internal/operations"
	"github.com/dapenginfo/server-panel-v4/internal/sitessl"
	"github.com/dapenginfo/server-panel-v4/internal/terminal"
	"github.com/gin-gonic/gin"
)

// PanelEnhancementsHandler serves the 16-module gap-closure endpoints:
// disk usage analysis, capacity forecasting, network diagnostics, visual
// systemd unit builder, safe cron wrapper, access log analytics, high-risk
// SQL guard, backup monthly reliability report, terminal snippets, and Docker
// lossless upgrade plans.
type PanelEnhancementsHandler struct {
	Exec       *hostexec.Executor
	Hosts      *hosts.AccessResolver
	Monitoring interface {
		History(ctx context.Context, hostID, rangeName string) ([]monitoring.HistoryPoint, error)
	}
	Backups *backupcenter.Service
}

func RegisterPanelEnhancementRoutes(group *gin.RouterGroup, handler *PanelEnhancementsHandler) {
	group.POST(generated.GinPath("storage.usage.analyze"), handler.AnalyzeDiskUsage)
	group.GET(generated.GinPath("monitoring.capacity.forecast"), handler.CapacityForecast)
	group.GET(generated.GinPath("monitoring.capacity"), handler.FleetCapacity)
	group.POST(generated.GinPath("network.diagnose"), handler.NetworkDiagnose)
	group.POST(generated.GinPath("services.unit.preview"), handler.SystemdUnitPreview)
	group.POST(generated.GinPath("cron.safe.wrap"), handler.SafeCronWrap)
	group.POST(generated.GinPath("websites.access.analytics"), handler.WebsiteAccessAnalytics)
	group.POST(generated.GinPath("docker.upgrade.plan"), handler.DockerUpgradePlan)
	group.POST(generated.GinPath("docker.upgrade.execute"), handler.DockerUpgradeExecute)
	group.POST(generated.GinPath("database.sql.inspect"), handler.SQLInspect)
	group.GET(generated.GinPath("backups.reliability.report"), handler.BackupReliabilityReport)
	group.GET(generated.GinPath("terminal.snippets.list"), handler.ListTerminalSnippets)
	group.POST(generated.GinPath("terminal.snippets.save"), handler.SaveTerminalSnippet)
	group.DELETE(generated.GinPath("terminal.snippets.delete"), handler.DeleteTerminalSnippet)
}

func (h *PanelEnhancementsHandler) AnalyzeDiskUsage(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var in generated.V8DiskUsageInput
	_ = c.ShouldBindJSON(&in)
	cmd, err := hoststorage.BuildDiskUsageCommand(in.Path)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if h == nil || h.Exec == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "host executor unavailable"})
		return
	}
	res, err := h.Exec.Run(c.Request.Context(), hosts.User{ID: actor.ID, Role: actor.Role}, c.Param("hostId"), cmd, 35*time.Second)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
		return
	}
	if res.TimedOut {
		c.JSON(http.StatusGatewayTimeout, gin.H{"success": false, "message": "directory usage scan timed out; try a smaller path such as /var or /opt"})
		return
	}
	report := hoststorage.ParseDiskUsageOutput(in.Path, res.Output, in.Limit)
	c.JSON(http.StatusOK, gin.H{"success": true, "report": report})
}

func (h *PanelEnhancementsHandler) CapacityForecast(c *gin.Context) {
	if _, ok := actorFromContext(c); !ok {
		return
	}
	hostID := c.Param("hostId")
	var pts []monitoring.HistoryPoint
	if h != nil && h.Monitoring != nil {
		if loaded, err := h.Monitoring.History(c.Request.Context(), hostID, "7d"); err == nil {
			pts = loaded
		}
	}
	report := monitoring.CapacityForecastReport{
		HostID:      hostID,
		Threshold:   95,
		GeneratedAt: time.Now().UTC(),
		Disk:        monitoring.ComputeMetricForecast("disk", pts, func(p monitoring.HistoryPoint) float64 { return p.DiskUsage.Maximum }, 95),
		Memory:      monitoring.ComputeMetricForecast("memory", pts, func(p monitoring.HistoryPoint) float64 { return p.Memory.Maximum }, 95),
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "report": report})
}

func (h *PanelEnhancementsHandler) NetworkDiagnose(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var in operations.NetworkDiagInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid network diagnostic input"})
		return
	}
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if kind == "ping" || kind == "port_owner" {
		cmd, err := operations.BuildHostDiagCommand(in)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
			return
		}
		if h == nil || h.Exec == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "host executor unavailable"})
			return
		}
		started := time.Now()
		res, err := h.Exec.Run(c.Request.Context(), hosts.User{ID: actor.ID, Role: actor.Role}, c.Param("hostId"), cmd, 15*time.Second)
		if err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "result": operations.NetworkDiagResult{
			Kind:      kind,
			Target:    in.Target,
			Port:      in.Port,
			OK:        res.ExitCode == 0,
			LatencyMs: time.Since(started).Milliseconds(),
			Summary:   "Host diagnostic completed",
			RawOutput: strings.TrimSpace(res.Output),
		}})
		return
	}
	result, err := operations.RunLocalNetworkDiag(c.Request.Context(), in, actor.Role == "admin")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

func (h *PanelEnhancementsHandler) SystemdUnitPreview(c *gin.Context) {
	if _, ok := actorFromContext(c); !ok {
		return
	}
	var in operations.SystemdUnitSpec
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid systemd unit spec"})
		return
	}
	preview, err := operations.RenderSystemdUnit(in)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "preview": preview})
}

func (h *PanelEnhancementsHandler) SafeCronWrap(c *gin.Context) {
	if _, ok := actorFromContext(c); !ok {
		return
	}
	var in operations.SafeCronSpec
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid cron spec"})
		return
	}
	result, err := operations.WrapSafeCronCommand(in)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

func (h *PanelEnhancementsHandler) WebsiteAccessAnalytics(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var in generated.V8AccessAnalyticsInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid access analytics input"})
		return
	}
	raw := in.RawLogs
	if strings.TrimSpace(raw) == "" && strings.TrimSpace(in.LogPath) != "" && h != nil && h.Exec != nil {
		p, err := hoststorage.ValidateUsageRoot(in.LogPath)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
			return
		}
		if res, err := h.Exec.Run(c.Request.Context(), hosts.User{ID: actor.ID, Role: actor.Role}, c.Param("hostId"), "tail -n 2000 '"+p+"'", 15*time.Second); err == nil {
			raw = res.Output
		}
	}
	analytics := sitessl.AnalyzeAccessLogs(raw, in.TopN)
	c.JSON(http.StatusOK, gin.H{"success": true, "analytics": analytics})
}

func (h *PanelEnhancementsHandler) DockerUpgradePlan(c *gin.Context) {
	if _, ok := actorFromContext(c); !ok {
		return
	}
	var in docker.ContainerUpgradePlanInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid container upgrade input"})
		return
	}
	plan, err := docker.BuildContainerUpgradePlan(in)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "plan": plan})
}

func (h *PanelEnhancementsHandler) FleetCapacity(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	items := []monitoring.HostCapacityItem{}
	if h != nil && h.Hosts != nil && h.Monitoring != nil {
		if visible, err := h.Hosts.AccessibleHosts(hosts.User{ID: actor.ID, Role: actor.Role}); err == nil {
			for _, host := range visible {
				if !host.Enabled {
					continue
				}
				pts, _ := h.Monitoring.History(c.Request.Context(), host.ID, "7d")
				items = append(items, monitoring.EvaluateHostCapacity(host.ID, host.Name, pts))
			}
		}
	}
	report := monitoring.BuildFleetCapacityReport(items, time.Now())
	c.JSON(http.StatusOK, gin.H{
		"success":     true,
		"generatedAt": report.GeneratedAt,
		"hosts":       report.Hosts,
		"summary":     report.Summary,
	})
}

func (h *PanelEnhancementsHandler) DockerUpgradeExecute(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if actor.Role != "admin" && actor.Role != "member" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "operator access required"})
		return
	}
	if h == nil || h.Exec == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "host executor unavailable"})
		return
	}
	var in docker.ContainerUpgradePlanInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid container upgrade input"})
		return
	}
	// Routes under /docker pass the gateway at view level and check their own
	// actions: replacing a container is a change.
	if levelErr := hosts.RequireLevel(h.Hosts, hosts.User{ID: actor.ID, Role: actor.Role}, c.Param("hostId"), hosts.LevelOperate); levelErr != nil {
		writeServiceError(c, levelErr)
		return
	}
	script, err := docker.BuildContainerUpgradeScript(in)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	res, runErr := h.Exec.Run(c.Request.Context(), hosts.User{ID: actor.ID, Role: actor.Role}, c.Param("hostId"), script, 180*time.Second)
	if runErr != nil {
		if errors.Is(runErr, hosts.ErrDenied) || errors.Is(runErr, hosts.ErrHostNotFound) || agentOffline(runErr) {
			writeServiceError(c, runErr)
			return
		}
		rolledBack := strings.Contains(res.Output, "__UPGRADE_ROLLED_BACK__")
		status := "failed"
		if rolledBack {
			status = "rolled_back"
		}
		c.JSON(http.StatusOK, gin.H{
			"success":     false,
			"status":      status,
			"container":   strings.TrimSpace(in.Container),
			"targetImage": strings.TrimSpace(in.TargetImage),
			"rolledBack":  rolledBack,
			"output":      res.Output,
			"message":     runErr.Error(),
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success":     true,
		"status":      "upgraded",
		"container":   strings.TrimSpace(in.Container),
		"targetImage": strings.TrimSpace(in.TargetImage),
		"rolledBack":  false,
		"output":      res.Output,
	})
}

func (h *PanelEnhancementsHandler) SQLInspect(c *gin.Context) {
	if _, ok := actorFromContext(c); !ok {
		return
	}
	var in generated.V8SQLInspectInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid sql input"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "report": database.InspectSQLRisk(in.Sql)})
}

func (h *PanelEnhancementsHandler) BackupReliabilityReport(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.Backups == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "backup service unavailable"})
		return
	}
	report, err := h.Backups.GenerateMonthlyReport(c.Request.Context(), hosts.User{ID: actor.ID, Role: actor.Role})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "report": report})
}

func (h *PanelEnhancementsHandler) ListTerminalSnippets(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "snippets": terminal.ListSnippets(c.Request.Context(), actor.ID)})
}

func (h *PanelEnhancementsHandler) SaveTerminalSnippet(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if strings.EqualFold(actor.Role, "readonly") {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "read-only accounts cannot save snippets"})
		return
	}
	var in terminal.Snippet
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid snippet input"})
		return
	}
	guard := terminal.InspectTerminalCommand(in.Command)
	saved, err := terminal.SaveSnippet(c.Request.Context(), actor.ID, in)
	if errors.Is(err, terminal.ErrSnippetNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "snippet": saved, "guard": guard})
}

func (h *PanelEnhancementsHandler) DeleteTerminalSnippet(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if strings.EqualFold(actor.Role, "readonly") {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "read-only accounts cannot delete snippets"})
		return
	}
	if err := terminal.DeleteSnippet(c.Request.Context(), actor.ID, c.Param("snippetId")); errors.Is(err, terminal.ErrSnippetNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
		return
	} else if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
