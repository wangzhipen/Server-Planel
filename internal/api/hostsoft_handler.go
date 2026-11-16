package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/hostsoft"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/dapenginfo/server-panel-v4/internal/trial"
	"github.com/gin-gonic/gin"
)

// HostSoftHandler serves package updates and rollback, runtime versions and
// configuration files on a host. Every route is for admins.
type HostSoftHandler struct {
	service *hostsoft.Service
	audit   *audit.Service
	trials  *trial.Service
}

func NewHostSoftHandler(service *hostsoft.Service, auditService *audit.Service) *HostSoftHandler {
	return &HostSoftHandler{service: service, audit: auditService}
}

func RegisterHostSoftRoutes(group *gin.RouterGroup, handler *HostSoftHandler) {
	group.GET(generated.GinPath("software.host.updates"), handler.Updates)
	group.POST(generated.GinPath("software.host.upgrade"), handler.Upgrade)
	group.GET(generated.GinPath("software.host.history"), handler.History)
	group.POST(generated.GinPath("software.host.rollback"), handler.Rollback)
	group.GET(generated.GinPath("software.host.runtimes"), handler.Runtimes)
	group.POST(generated.GinPath("software.host.runtimes.switch"), handler.SwitchRuntime)
	group.GET(generated.GinPath("software.host.configs"), handler.Configs)
	group.GET(generated.GinPath("software.host.config"), handler.Config)
	group.PUT(generated.GinPath("software.host.config.save"), handler.SaveConfig)
	group.GET(generated.GinPath("services.unit"), handler.Unit)
	group.PUT(generated.GinPath("services.unit.save"), handler.SaveUnit)
	group.DELETE(generated.GinPath("services.unit.delete"), handler.DeleteUnit)
	group.PUT(generated.GinPath("services.policy.save"), handler.SavePolicy)
	group.GET(generated.GinPath("processes.tree"), handler.ProcessTree)
	group.GET(generated.GinPath("network.firewallHits"), handler.FirewallHits)
	group.GET(generated.GinPath("compose.project"), handler.ComposeProject)
	group.PUT(generated.GinPath("compose.save"), handler.SaveCompose)
	group.PUT(generated.GinPath("compose.env"), handler.SaveComposeEnv)
	group.POST(generated.GinPath("network.speedtest"), handler.SpeedTest)
	group.GET(generated.GinPath("network.speedHistory"), handler.SpeedHistory)
	group.POST(generated.GinPath("network.dnsCompare"), handler.DNSCompare)
	group.GET(generated.GinPath("processes.detail"), handler.Process)
}

// ProcessTree lists every process with its parent.
func (h *HostSoftHandler) ProcessTree(c *gin.Context) {
	_, user, ok := h.ready(c)
	if !ok {
		return
	}
	items, err := h.service.Tree(c.Request.Context(), user, c.Param("hostId"))
	if err != nil {
		writeHostSoftError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "processes": items})
}

// Process reads one process in detail; secret-looking environment values
// are masked.
func (h *HostSoftHandler) Process(c *gin.Context) {
	_, user, ok := h.ready(c)
	if !ok {
		return
	}
	pid, err := strconv.Atoi(c.Param("pid"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "PID 无效"})
		return
	}
	detail, err := h.service.Process(c.Request.Context(), user, c.Param("hostId"), pid)
	if err != nil {
		writeHostSoftError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "process": detail})
}

// Unit reads a systemd service's unit, dependencies and policy.
func (h *HostSoftHandler) Unit(c *gin.Context) {
	_, user, ok := h.ready(c)
	if !ok {
		return
	}
	unit, err := h.service.GetUnit(c.Request.Context(), user, c.Param("hostId"), c.Param("serviceName"))
	if err != nil {
		writeHostSoftError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "unit": unit})
}

// SaveUnit writes a whole unit file after systemd accepts it.
func (h *HostSoftHandler) SaveUnit(c *gin.Context) {
	principal, user, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		Content string       `json:"content"`
		Start   bool         `json:"start"`
		Trial   *TrialOption `json:"trial"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	opened, ok := h.changeGuard(c, principal, hostsoft.TrialUnit, trial.Target{HostID: c.Param("hostId"), Object: c.Param("serviceName")}, input.Trial, input.Start)
	if !ok {
		return
	}
	result, err := h.service.SaveUnit(c.Request.Context(), user, c.Param("hostId"), c.Param("serviceName"), input.Content, input.Start)
	h.record(c, principal, "services.unit.save", c.Param("serviceName"), err)
	opened = h.settle(c.Request.Context(), opened, err)
	if err != nil {
		writeHostSoftError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result, "trial": opened})
}

// DeleteUnit removes a self-made service unit (stopped, disabled, a copy kept).
func (h *HostSoftHandler) DeleteUnit(c *gin.Context) {
	principal, user, ok := h.ready(c)
	if !ok {
		return
	}
	result, err := h.service.DeleteUnit(c.Request.Context(), user, c.Param("hostId"), c.Param("serviceName"))
	h.record(c, principal, "services.unit.delete", c.Param("serviceName"), err)
	if err != nil {
		writeHostSoftError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

// ComposeProject reads a compose file, its .env (secrets masked) and the
// state of its services.
func (h *HostSoftHandler) ComposeProject(c *gin.Context) {
	_, user, ok := h.ready(c)
	if !ok {
		return
	}
	project, err := h.service.GetCompose(c.Request.Context(), user, c.Param("hostId"), c.Query("file"))
	if err != nil {
		writeHostSoftError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "project": project})
}

// SaveCompose writes a compose file that docker compose accepts.
func (h *HostSoftHandler) SaveCompose(c *gin.Context) {
	principal, user, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		File    string       `json:"file"`
		Content string       `json:"content"`
		Up      bool         `json:"up"`
		Trial   *TrialOption `json:"trial"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	opened, ok := h.changeGuard(c, principal, hostsoft.TrialCompose, trial.Target{HostID: c.Param("hostId"), Object: input.File}, input.Trial, input.Up)
	if !ok {
		return
	}
	output, err := h.service.SaveCompose(c.Request.Context(), user, c.Param("hostId"), input.File, input.Content, input.Up)
	h.record(c, principal, "compose.save", input.File, err)
	opened = h.settle(c.Request.Context(), opened, err)
	if err != nil {
		writeHostSoftError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "output": output, "trial": opened})
}

// SaveComposeEnv rewrites a project's .env; masked values stay as they are.
func (h *HostSoftHandler) SaveComposeEnv(c *gin.Context) {
	principal, user, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		File    string              `json:"file"`
		Entries []hostsoft.EnvEntry `json:"entries"`
		Up      bool                `json:"up"`
		Trial   *TrialOption        `json:"trial"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	opened, ok := h.changeGuard(c, principal, hostsoft.TrialCompose, trial.Target{HostID: c.Param("hostId"), Object: input.File}, input.Trial, input.Up)
	if !ok {
		return
	}
	output, err := h.service.SaveEnv(c.Request.Context(), user, c.Param("hostId"), input.File, input.Entries, input.Up)
	h.record(c, principal, "compose.env", input.File, err)
	opened = h.settle(c.Request.Context(), opened, err)
	if err != nil {
		writeHostSoftError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "output": output, "trial": opened})
}

// FirewallHits lists the firewall rules with their packet counters.
func (h *HostSoftHandler) FirewallHits(c *gin.Context) {
	_, user, ok := h.ready(c)
	if !ok {
		return
	}
	hits, policies, err := h.service.FirewallHits(c.Request.Context(), user, c.Param("hostId"))
	if err != nil {
		writeHostSoftError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "hits": hits, "policies": policies})
}

// SpeedTest downloads from a URL on the host and records the speed.
func (h *HostSoftHandler) SpeedTest(c *gin.Context) {
	principal, user, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		URL string `json:"url"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	result, err := h.service.SpeedTest(c.Request.Context(), user, c.Param("hostId"), input.URL)
	h.record(c, principal, "network.speedtest", input.URL, err)
	if err != nil {
		writeHostSoftError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

// SpeedHistory returns the host's past bandwidth tests.
func (h *HostSoftHandler) SpeedHistory(c *gin.Context) {
	_, user, ok := h.ready(c)
	if !ok {
		return
	}
	results, err := h.service.SpeedHistory(c.Request.Context(), user, c.Param("hostId"))
	if err != nil {
		writeHostSoftError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "results": results})
}

// DNSCompare resolves a name with public resolvers (from the panel) and
// with the host's own resolver.
func (h *HostSoftHandler) DNSCompare(c *gin.Context) {
	_, user, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		Name string `json:"name"`
		Type string `json:"type"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	answers, err := hostsoft.DNSCompare(c.Request.Context(), input.Name, input.Type)
	if err != nil {
		writeHostSoftError(c, err)
		return
	}
	response := gin.H{"success": true, "answers": answers, "host": []string{}}
	// The host's resolver answers addresses only.
	if kind := strings.ToUpper(strings.TrimSpace(input.Type)); kind == "" || kind == "A" || kind == "AAAA" {
		records, hostErr := h.service.HostResolve(c.Request.Context(), user, c.Param("hostId"), input.Name)
		if hostErr != nil {
			response["hostError"] = hostErr.Error()
		} else {
			response["host"] = records
		}
	}
	c.JSON(http.StatusOK, gin.H(response))
}

// SavePolicy sets the restart policy and resource limits.
func (h *HostSoftHandler) SavePolicy(c *gin.Context) {
	principal, user, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		hostsoft.Policy
		RestartNow bool `json:"restartNow"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	result, err := h.service.SavePolicy(c.Request.Context(), user, c.Param("hostId"), c.Param("serviceName"), input.Policy, input.RestartNow)
	h.record(c, principal, "services.policy.save", c.Param("serviceName"), err)
	if err != nil {
		writeHostSoftError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

func (h *HostSoftHandler) ready(c *gin.Context) (server.Principal, hosts.User, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return server.Principal{}, hosts.User{}, false
	}
	if principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return server.Principal{}, hosts.User{}, false
	}
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "software management is unavailable"})
		return server.Principal{}, hosts.User{}, false
	}
	return principal, hosts.User{ID: principal.ID, Role: principal.Role}, true
}

func (h *HostSoftHandler) record(c *gin.Context, principal server.Principal, action, target string, err error) {
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	audit.RecordBestEffort(c.Request.Context(), h.audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: action, HostID: c.Param("hostId"), Target: target, Outcome: outcome})
}

func writeHostSoftError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, hostsoft.ErrInvalid):
		message := err.Error()
		if _, reason, ok := strings.Cut(message, ": "); ok {
			message = reason
		}
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": message})
	case errors.Is(err, hostsoft.ErrUnsupported):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, hosts.ErrDenied):
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
	case errors.Is(err, context.DeadlineExceeded):
		c.JSON(http.StatusGatewayTimeout, gin.H{"success": false, "message": "主机执行超时"})
	default:
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
	}
}

func (h *HostSoftHandler) Updates(c *gin.Context) {
	if _, user, ok := h.ready(c); ok {
		result, err := h.service.Updates(c.Request.Context(), user, c.Param("hostId"))
		if err != nil {
			writeHostSoftError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "updates": result})
	}
}

func (h *HostSoftHandler) Upgrade(c *gin.Context) {
	principal, user, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		Packages []string `json:"packages"`
		All      bool     `json:"all"`
	}
	if c.ShouldBindJSON(&input) != nil || (len(input.Packages) == 0 && !input.All) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "choose packages, or all"})
		return
	}
	if input.All {
		input.Packages = nil
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 11*time.Minute)
	defer cancel()
	output, err := h.service.Upgrade(ctx, user, c.Param("hostId"), input.Packages)
	target := strings.Join(input.Packages, " ")
	if input.All {
		target = "all"
	}
	h.record(c, principal, "software.host.upgrade", target, err)
	if err != nil {
		writeHostSoftError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "output": output})
}

func (h *HostSoftHandler) History(c *gin.Context) {
	if _, user, ok := h.ready(c); ok {
		items, err := h.service.History(c.Request.Context(), user, c.Param("hostId"))
		if err != nil {
			writeHostSoftError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "items": items})
	}
}

func (h *HostSoftHandler) Rollback(c *gin.Context) {
	principal, user, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 11*time.Minute)
	defer cancel()
	output, err := h.service.Rollback(ctx, user, c.Param("hostId"), input.Name, input.Version)
	h.record(c, principal, "software.host.rollback", input.Name+" "+input.Version, err)
	if err != nil {
		writeHostSoftError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "output": output})
}

func (h *HostSoftHandler) Runtimes(c *gin.Context) {
	if _, user, ok := h.ready(c); ok {
		items, err := h.service.Runtimes(c.Request.Context(), user, c.Param("hostId"))
		if err != nil {
			writeHostSoftError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "items": items})
	}
}

func (h *HostSoftHandler) SwitchRuntime(c *gin.Context) {
	principal, user, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}
	if c.ShouldBindJSON(&input) != nil || input.Name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	items, err := h.service.SwitchRuntime(c.Request.Context(), user, c.Param("hostId"), input.Name, input.Path)
	h.record(c, principal, "software.host.runtime", input.Name+" "+input.Path, err)
	if err != nil {
		writeHostSoftError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "items": items})
}

func (h *HostSoftHandler) Configs(c *gin.Context) {
	if _, user, ok := h.ready(c); ok {
		items, err := h.service.ListConfigs(c.Request.Context(), user, c.Param("hostId"))
		if err != nil {
			writeHostSoftError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "items": items})
	}
}

func (h *HostSoftHandler) Config(c *gin.Context) {
	if _, user, ok := h.ready(c); ok {
		file, err := h.service.ReadConfig(c.Request.Context(), user, c.Param("hostId"), c.Param("configId"), c.Query("backup"))
		if err != nil {
			writeHostSoftError(c, err)
			return
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusOK, gin.H{"success": true, "file": file})
	}
}

func (h *HostSoftHandler) SaveConfig(c *gin.Context) {
	principal, user, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		Content string       `json:"content"`
		Apply   bool         `json:"apply"`
		Trial   *TrialOption `json:"trial"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	opened, ok := h.changeGuard(c, principal, hostsoft.TrialConfig, trial.Target{HostID: c.Param("hostId"), Object: c.Param("configId"), Label: hostsoft.ConfigTitle(c.Param("configId"))}, input.Trial, input.Apply)
	if !ok {
		return
	}
	result, err := h.service.SaveConfig(c.Request.Context(), user, c.Param("hostId"), c.Param("configId"), input.Content, input.Apply)
	h.record(c, principal, "software.host.config", c.Param("configId"), err)
	opened = h.settle(c.Request.Context(), opened, err)
	if opened != nil && !result.Applied {
		// The new file did not take effect: on trial that is "worse"
		// already, so put the old one back now.
		if reverted, revertErr := h.trials.RevertWith(context.WithoutCancel(c.Request.Context()), opened.ID, "生效失败，已退回原文件", "Applying it failed, so the old file was put back", "system"); revertErr == nil || reverted.ID != "" {
			opened = &reverted
		}
	}
	if err != nil {
		writeHostSoftError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result, "trial": opened})
}
