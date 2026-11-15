package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/security"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// Host-side Security Center routes: tool status, scans, reports, fail2ban
// and file quarantine.

func operatorName(principal server.Principal) string {
	if principal.Username != "" {
		return principal.Username
	}
	return principal.ID
}

func (h *SecurityHandler) Tools(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	tools, err := h.service.ToolStatus(c.Request.Context(), c.Param("hostId"), c.Query("fresh") == "1")
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "tools": tools})
}

func (h *SecurityHandler) Scan(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		Tool  string `json:"tool"`
		Scope string `json:"scope"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	job, err := h.service.StartScan(c.Request.Context(), c.Param("hostId"), input.Tool, input.Scope, operatorName(principal))
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	h.record(c, principal, "security.scan."+job.Tool, job.HostID, job.ID, "scan started "+job.Scope)
	c.JSON(http.StatusAccepted, gin.H{"success": true, "job": job})
}

func (h *SecurityHandler) Report(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	report, created, err := h.service.Report(c.Request.Context(), c.Param("hostId"), c.Param("tool"))
	if errors.Is(err, security.ErrNotFound) {
		c.JSON(http.StatusOK, gin.H{"success": true, "report": nil})
		return
	}
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "report": report, "createdAt": created})
}

func (h *SecurityHandler) Fail2banSetup(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	if err := h.service.SetupFail2ban(c.Request.Context(), c.Param("hostId")); err != nil {
		writeSecurityError(c, err)
		return
	}
	h.record(c, principal, "security.fail2ban.setup", c.Param("hostId"), "sshd", "fail2ban protection applied")
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *SecurityHandler) Fail2banRefresh(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	status, err := h.service.RefreshBans(c.Request.Context(), c.Param("hostId"))
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "report": status})
}

func (h *SecurityHandler) Fail2banBan(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		Jail string `json:"jail"`
		IP   string `json:"ip"`
		Ban  bool   `json:"ban"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	if err := h.service.SetBan(security.WithOperator(c.Request.Context(), c.ClientIP()), c.Param("hostId"), input.Jail, input.IP, input.Ban); err != nil {
		writeSecurityError(c, err)
		return
	}
	action := "security.fail2ban.unban"
	if input.Ban {
		action = "security.fail2ban.ban"
	}
	h.record(c, principal, action, c.Param("hostId"), input.IP, input.Jail)
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *SecurityHandler) Jobs(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	jobs, err := h.service.Jobs(c.Request.Context(), c.Query("hostId"), limit)
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "jobs": jobs})
}

func (h *SecurityHandler) Job(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	job, err := h.service.Job(c.Request.Context(), c.Param("jobId"))
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "job": job})
}

func (h *SecurityHandler) FileAction(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		Action string `json:"action"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	event, err := h.service.FileAction(c.Request.Context(), c.Param("eventId"), input.Action, operatorName(principal))
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	h.record(c, principal, "security.file."+input.Action, event.HostID, event.Evidence["path"], event.Title)
	c.JSON(http.StatusOK, gin.H{"success": true, "event": event})
}

func (h *SecurityHandler) Settings(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": h.service.Settings(c.Request.Context())})
}

func (h *SecurityHandler) SaveSettings(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input security.Settings
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	settings, err := h.service.SaveSettings(c.Request.Context(), input)
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	h.record(c, principal, "security.settings.update", "", "settings", "security settings updated")
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": settings})
}

func (h *SecurityHandler) InstallTool(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	job, err := h.service.InstallTool(c.Request.Context(), c.Param("hostId"), c.Param("tool"), operatorName(principal))
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	h.record(c, principal, "security.tool.install", job.HostID, c.Param("tool"), "install started")
	c.JSON(http.StatusAccepted, gin.H{"success": true, "job": job})
}

// Batch runs one action on one or more hosts as a Task Center task.
func (h *SecurityHandler) Batch(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		Action  string   `json:"action"`
		HostIDs []string `json:"hostIds"`
		Param   string   `json:"param"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	task, err := h.service.StartBatch(c.Request.Context(), hosts.User{ID: principal.ID, Role: principal.Role}, operatorName(principal), input.Action, input.Param, input.HostIDs)
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	h.record(c, principal, "security.batch."+input.Action, task.HostID, task.ID, task.Name)
	c.JSON(http.StatusAccepted, gin.H{"success": true, "task": task})
}

func (h *SecurityHandler) Components(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "components": security.Components, "actions": security.BatchActions})
}

func (h *SecurityHandler) Precheck(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	result, err := h.service.Precheck(c.Request.Context(), c.Param("hostId"))
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "precheck": result})
}

func policyKind(kind string) bool { return kind == "ssh" || kind == "firewall" || kind == "hardening" }

func (h *SecurityHandler) Policies(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	kind := c.Param("kind")
	if !policyKind(kind) {
		writeSecurityError(c, security.ErrInvalid)
		return
	}
	versions, err := h.service.Store.Policies(c.Request.Context(), kind)
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	states, err := h.service.Store.PolicyHosts(c.Request.Context(), kind)
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	var defaults any = security.DefaultSSHPolicy()
	var catalog any
	switch kind {
	case "firewall":
		defaults = security.FirewallPolicy{Rules: []security.FirewallPolicyRule{}}
	case "hardening":
		defaults, catalog = security.DefaultHardeningPolicy(), security.HardeningCatalog
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "versions": versions, "hosts": states, "defaults": defaults, "catalog": catalog})
}

func (h *SecurityHandler) SavePolicy(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	kind := c.Param("kind")
	var input struct {
		Content json.RawMessage `json:"content"`
		Note    string          `json:"note"`
	}
	if !policyKind(kind) || c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	var version security.PolicyVersion
	var err error
	if kind == "ssh" {
		var policy security.SSHPolicy
		if err = json.Unmarshal(input.Content, &policy); err == nil {
			version, err = h.service.SaveSSHPolicy(c.Request.Context(), policy, input.Note, operatorName(principal))
		}
	} else if kind == "hardening" {
		var policy security.HardeningPolicy
		if err = json.Unmarshal(input.Content, &policy); err == nil {
			version, err = h.service.SaveHardeningPolicy(c.Request.Context(), policy, input.Note, operatorName(principal))
		}
	} else {
		var policy security.FirewallPolicy
		if err = json.Unmarshal(input.Content, &policy); err == nil {
			version, err = h.service.SaveFirewallPolicy(c.Request.Context(), policy, input.Note, operatorName(principal))
		}
	}
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	h.record(c, principal, "security.policy.save", "", kind, strconv.Itoa(version.Version))
	c.JSON(http.StatusCreated, gin.H{"success": true, "version": version})
}

func (h *SecurityHandler) PreviewPolicy(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	kind := c.Param("kind")
	version, _ := strconv.Atoi(c.Query("version"))
	if !policyKind(kind) || version < 1 || c.Query("hostId") == "" {
		writeSecurityError(c, security.ErrInvalid)
		return
	}
	var changes []security.PolicyChange
	var blockers, warnings []string
	var err error
	if kind == "ssh" {
		changes, blockers, err = h.service.PreviewSSHPolicy(c.Request.Context(), c.Query("hostId"), version)
		warnings = security.SSHLoosening(changes)
	} else if kind == "hardening" {
		changes, blockers, warnings, err = h.service.PreviewHardeningPolicy(c.Request.Context(), c.Query("hostId"), version)
	} else {
		changes, blockers, warnings, err = h.service.PreviewFirewallPolicy(c.Request.Context(), c.Query("hostId"), version)
	}
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	unchanged := h.service.PolicyUnchanged(c.Request.Context(), kind, c.Query("hostId"), version)
	c.JSON(http.StatusOK, gin.H{"success": true, "changes": changes, "unchanged": unchanged, "blockers": blockers, "warnings": warnings})
}

func (h *SecurityHandler) Resources(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	result, err := h.service.Resources(c.Request.Context(), c.Param("hostId"))
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "resources": result})
}

func (h *SecurityHandler) SpeedTest(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	var input struct {
		URL        string   `json:"url"`
		Resolve    string   `json:"resolve"`
		HostIDs    []string `json:"hostIds"`
		SiteHostID string   `json:"siteHostId"`
		Domain     string   `json:"domain"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	report, err := h.service.SpeedTest(c.Request.Context(), input.URL, input.Resolve, input.HostIDs, input.SiteHostID)
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	if input.SiteHostID != "" && input.Domain != "" {
		h.service.SaveSiteReport(c.Request.Context(), input.SiteHostID, "speed", input.Domain, report)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "report": report})
}

func (h *SecurityHandler) OptimizeSite(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		HostID  string   `json:"hostId"`
		Domain  string   `json:"domain"`
		Options []string `json:"options"`
		Proxy   bool     `json:"proxy"`
	}
	if c.ShouldBindJSON(&input) != nil || input.HostID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	message, err := h.service.OptimizeSite(c.Request.Context(), input.HostID, input.Domain, input.Options, input.Proxy)
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	h.record(c, principal, "security.site.optimize", input.HostID, input.Domain, strings.Join(input.Options, ","))
	c.JSON(http.StatusOK, gin.H{"success": true, "message": message})
}

func (h *SecurityHandler) Tamper(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	sites, err := h.service.TamperStatus(c.Request.Context(), c.Param("hostId"))
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "sites": sites, "defaults": security.DefaultTamperExcludes})
}

func (h *SecurityHandler) TamperAction(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		Action   string   `json:"action"`
		Domain   string   `json:"domain"`
		Root     string   `json:"root"`
		Mode     string   `json:"mode"`
		Excludes []string `json:"excludes"`
		Minutes  int      `json:"minutes"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	ctx, hostID := c.Request.Context(), c.Param("hostId")
	slug := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(input.Domain)), ".", "-")
	var site security.TamperSite
	var err error
	switch input.Action {
	case "enable":
		site, err = h.service.EnableTamper(ctx, hostID, input.Domain, input.Root, input.Mode, input.Excludes)
	case "accept":
		site, err = h.service.AcceptTamper(ctx, hostID, slug)
	case "unlock":
		err = h.service.UnlockTamper(ctx, hostID, slug, input.Minutes)
	case "disable":
		err = h.service.DisableTamper(ctx, hostID, slug)
	default:
		err = security.ErrInvalid
	}
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	h.record(c, principal, "security.tamper."+input.Action, hostID, input.Domain, input.Mode)
	c.JSON(http.StatusOK, gin.H{"success": true, "site": site})
}

// SSHKeys is the login key audit across every host.
func (h *SecurityHandler) SSHKeys(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	audit, err := h.service.SSHKeys(c.Request.Context())
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "audit": audit})
}

// CISGap maps the stored checks of every Linux host to CIS recommendations.
func (h *SecurityHandler) CISGap(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	report, err := h.service.CISGap(c.Request.Context())
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "report": report})
}

func (h *SecurityHandler) AgentVersions(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	rows, release, err := h.service.AgentVersions(c.Request.Context())
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "hosts": rows, "release": release})
}
