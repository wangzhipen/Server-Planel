package api

import (
	"context"
	"errors"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/logctx"
	"net/http"
	"strconv"
	"strings"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/security"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// SecurityHandler serves the Security Center: events, their handling status
// and the whitelist. Every route is admin-only.
type SecurityHandler struct {
	service *security.Service
	audit   *audit.Service
}

func NewSecurityHandler(service *security.Service, auditService *audit.Service) *SecurityHandler {
	return &SecurityHandler{service: service, audit: auditService}
}

func RegisterSecurityRoutes(group *gin.RouterGroup, handler *SecurityHandler) {
	group.GET(generated.GinPath("security.overview"), handler.Overview)
	group.GET(generated.GinPath("security.periodReport"), handler.PeriodReport)
	group.GET(generated.GinPath("security.guard"), handler.Guard)
	group.POST(generated.GinPath("security.guardAction"), handler.GuardAction)
	group.GET(generated.GinPath("security.events"), handler.Events)
	group.GET(generated.GinPath("security.event"), handler.Event)
	group.POST(generated.GinPath("security.eventStatus"), handler.SetStatus)
	group.GET(generated.GinPath("security.whitelist"), handler.Whitelist)
	group.GET(generated.GinPath("security.exceptions"), handler.Exceptions)
	group.DELETE(generated.GinPath("security.exceptionEnd"), handler.EndException)
	group.POST(generated.GinPath("security.whitelistAdd"), handler.AddWhitelist)
	group.DELETE(generated.GinPath("security.whitelistDelete"), handler.DeleteWhitelist)
	group.GET(generated.GinPath("security.tools"), handler.Tools)
	group.POST(generated.GinPath("security.batch"), handler.Batch)
	group.GET(generated.GinPath("security.policies"), handler.Policies)
	group.GET(generated.GinPath("security.resources"), handler.Resources)
	group.GET(generated.GinPath("security.agents"), handler.AgentVersions)
	group.GET(generated.GinPath("security.sshKeys"), handler.SSHKeys)
	group.GET(generated.GinPath("security.cis"), handler.CISGap)
	group.POST(generated.GinPath("security.speedtest"), handler.SpeedTest)
	group.POST(generated.GinPath("security.siteOptimize"), handler.OptimizeSite)
	group.GET(generated.GinPath("security.tamper"), handler.Tamper)
	group.POST(generated.GinPath("security.tamperAction"), handler.TamperAction)
	group.GET(generated.GinPath("security.clamav"), handler.ClamAV)
	group.POST(generated.GinPath("security.clamavAction"), handler.ClamAVAction)
	group.GET(generated.GinPath("security.isolations"), handler.Isolations)
	group.GET(generated.GinPath("security.isolation"), handler.IsolationStatus)
	group.POST(generated.GinPath("security.isolate"), handler.Isolate)
	group.DELETE(generated.GinPath("security.unisolate"), handler.Unisolate)
	group.POST(generated.GinPath("security.policySave"), handler.SavePolicy)
	group.GET(generated.GinPath("security.policyPreview"), handler.PreviewPolicy)
	group.GET(generated.GinPath("security.components"), handler.Components)
	group.GET(generated.GinPath("security.precheck"), handler.Precheck)
	group.POST(generated.GinPath("security.toolInstall"), handler.InstallTool)
	group.POST(generated.GinPath("security.scan"), handler.Scan)
	group.GET(generated.GinPath("security.report"), handler.Report)
	group.POST(generated.GinPath("security.fail2banSetup"), handler.Fail2banSetup)
	group.POST(generated.GinPath("security.fail2banRefresh"), handler.Fail2banRefresh)
	group.POST(generated.GinPath("security.fail2banBan"), handler.Fail2banBan)
	group.GET(generated.GinPath("security.jobs"), handler.Jobs)
	group.GET(generated.GinPath("security.job"), handler.Job)
	group.POST(generated.GinPath("security.fileAction"), handler.FileAction)
	group.GET(generated.GinPath("security.settings"), handler.Settings)
	group.PUT(generated.GinPath("security.settingsSave"), handler.SaveSettings)
}

func (h *SecurityHandler) ready(c *gin.Context) (server.Principal, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return server.Principal{}, false
	}
	if principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return server.Principal{}, false
	}
	if h == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "security center unavailable"})
		return server.Principal{}, false
	}
	return principal, true
}

func (h *SecurityHandler) record(c *gin.Context, principal server.Principal, action, hostID, target, message string) {
	audit.RecordBestEffort(c.Request.Context(), h.audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: action, HostID: hostID, Target: target, Outcome: "success", Message: message})
}

func writeSecurityError(c *gin.Context, err error) {
	logctx.Warn(logctx.With(c.Request.Context(), logctx.Fields{Host: c.Param("hostId")}), "security request failed", "method", c.Request.Method, "path", c.Request.URL.Path, "error", err)
	switch {
	case agentOffline(err):
		writeAgentOffline(c)
	case errors.Is(err, security.ErrHostUnavailable):
		c.Header("Retry-After", "2")
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "host connection temporarily unavailable; retry shortly"})
	case errors.Is(err, security.ErrCheckTimeout), errors.Is(err, context.DeadlineExceeded):
		c.JSON(http.StatusGatewayTimeout, gin.H{"success": false, "message": "host check timed out; retry after checking host load"})
	case errors.Is(err, security.ErrCheckFailed):
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": "host check returned an incomplete or failed result"})
	case errors.Is(err, security.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, security.ErrClamAVInput):
		message := err.Error()
		if _, reason, ok := strings.Cut(message, ": "); ok {
			message = reason
		}
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": message})
	case errors.Is(err, security.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, security.ErrIsolation):
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, security.ErrBusy), errors.Is(err, security.ErrProtected), errors.Is(err, security.ErrAgentCurrent), errors.Is(err, security.ErrAgentOffline):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, security.ErrToolAbsent), errors.Is(err, security.ErrGuardUnavailable), errors.Is(err, security.ErrNoRoot):
		c.JSON(http.StatusPreconditionFailed, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, security.ErrNoRunner):
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": err.Error()})
	default:
		writeServiceError(c, err)
	}
}

// PeriodReport summarises the last days (?days=7, 1–90).
func (h *SecurityHandler) PeriodReport(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	days, err := strconv.Atoi(c.DefaultQuery("days", "7"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid days"})
		return
	}
	report, err := h.service.BuildReport(c.Request.Context(), days)
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "report": report})
}

func (h *SecurityHandler) Guard(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	status, err := h.service.GuardStatus(c.Request.Context(), c.Param("hostId"))
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "guard": status})
}

// GuardAction blocks or unblocks an address, closes or opens a port, or
// turns real-time monitoring on or off on one host.
func (h *SecurityHandler) GuardAction(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		Action string `json:"action"`
		IP     string `json:"ip"`
		Ports  string `json:"ports"`
		Hours  int    `json:"hours"`
		Note   string `json:"note"`
		Port   int    `json:"port"`
		Proto  string `json:"proto"`
		On     bool   `json:"on"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	ctx, hostID := security.WithOperator(c.Request.Context(), c.ClientIP()), c.Param("hostId")
	var err error
	target := input.IP
	switch input.Action {
	case "block":
		_, err = h.service.BlockIP(ctx, hostID, input.IP, input.Ports, input.Hours, guardNoteOr(input.Note, "手动封禁 · "+operatorName(principal)))
	case "unblock":
		err = h.service.UnblockIP(ctx, hostID, input.IP)
	case "close":
		target = fmt.Sprintf("%d/%s", input.Port, input.Proto)
		err = h.service.ClosePort(ctx, hostID, input.Port, input.Proto, input.Note)
	case "open":
		target = fmt.Sprintf("%d/%s", input.Port, input.Proto)
		err = h.service.OpenPort(ctx, hostID, input.Port, input.Proto)
	case "monitor":
		target = fmt.Sprintf("%t", input.On)
		_, err = h.service.SetGuardMonitoring(ctx, hostID, input.On)
	default:
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "unknown action"})
		return
	}
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	h.record(c, principal, "security.guard."+input.Action, hostID, target, input.Ports)
	status, err := h.service.GuardStatus(ctx, hostID)
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "guard": status})
}

func (h *SecurityHandler) Overview(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	overview, err := h.service.Overview(c.Request.Context())
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "overview": overview})
}

func (h *SecurityHandler) Events(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	offset, _ := strconv.Atoi(c.Query("offset"))
	events, total, err := h.service.List(c.Request.Context(), security.Filter{HostID: c.Query("hostId"), Category: c.Query("category"), Severity: c.Query("severity"), Status: c.Query("status"), Query: c.Query("q"), Limit: limit, Offset: offset})
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "events": events, "total": total})
}

func (h *SecurityHandler) Event(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	event, err := h.service.Get(c.Request.Context(), c.Param("eventId"))
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "event": event})
}

func (h *SecurityHandler) SetStatus(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		Status string `json:"status"`
		Note   string `json:"note"`
		Days   int    `json:"days"` // ignore: accept the finding for this many days
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	by := principal.Username
	if by == "" {
		by = principal.ID
	}
	event, err := h.service.SetStatus(c.Request.Context(), c.Param("eventId"), security.Status(input.Status), by, input.Note, input.Days)
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	message := event.Title
	if input.Days > 0 {
		message += " (exception " + strconv.Itoa(input.Days) + "d)"
	}
	h.record(c, principal, "security.event."+input.Status, event.HostID, event.ID, message)
	c.JSON(http.StatusOK, gin.H{"success": true, "event": event})
}

func (h *SecurityHandler) Exceptions(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "exceptions": h.service.Exceptions(c.Request.Context())})
}

func (h *SecurityHandler) EndException(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	item, err := h.service.EndException(c.Request.Context(), c.Param("eventId"))
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	h.record(c, principal, "security.exception.end", item.HostID, item.EventID, item.Title)
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// Isolations lists the hosts the panel last left isolated.
func (h *SecurityHandler) Isolations(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "items": h.service.Isolations(c.Request.Context())})
}

// IsolationStatus asks the host whether it is isolated now.
func (h *SecurityHandler) IsolationStatus(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	state, err := h.service.IsolationStatus(c.Request.Context(), c.Param("hostId"))
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "isolation": state})
}

// Isolate cuts a host off the network except for the panel.
func (h *SecurityHandler) Isolate(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		Keep    []string `json:"keep"`
		Note    string   `json:"note"`
		Confirm bool     `json:"confirm"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || !input.Confirm {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "isolating a host needs confirm: true"})
		return
	}
	hostID := c.Param("hostId")
	state, err := h.service.Isolate(c.Request.Context(), hostID, input.Keep, input.Note, principal.Username)
	if err != nil {
		audit.RecordBestEffort(c.Request.Context(), h.audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "security.host.isolate", HostID: hostID, Target: hostID, Outcome: "failure", Message: err.Error()})
		writeSecurityError(c, err)
		return
	}
	h.record(c, principal, "security.host.isolate", hostID, state.HostName, "keep="+strings.Join(state.Allowed, ",")+" "+state.Note)
	c.JSON(http.StatusOK, gin.H{"success": true, "isolation": state})
}

// Unisolate lifts a host's isolation.
func (h *SecurityHandler) Unisolate(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	hostID := c.Param("hostId")
	state, err := h.service.Unisolate(c.Request.Context(), hostID, principal.Username)
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	h.record(c, principal, "security.host.unisolate", hostID, state.HostName, "")
	c.JSON(http.StatusOK, gin.H{"success": true, "isolation": state})
}

func (h *SecurityHandler) Whitelist(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	entries, err := h.service.Whitelist(c.Request.Context())
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "entries": entries})
}

func (h *SecurityHandler) AddWhitelist(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		Kind   string `json:"kind"`
		Value  string `json:"value"`
		HostID string `json:"hostId"`
		Note   string `json:"note"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	by := principal.Username
	if by == "" {
		by = principal.ID
	}
	entry, err := h.service.AddWhitelist(c.Request.Context(), security.WhitelistEntry{Kind: input.Kind, Value: input.Value, HostID: input.HostID, Note: input.Note, CreatedBy: by})
	if err != nil {
		writeSecurityError(c, err)
		return
	}
	h.record(c, principal, "security.whitelist.add", entry.HostID, entry.ID, entry.Kind+"="+entry.Value)
	c.JSON(http.StatusCreated, gin.H{"success": true, "entry": entry})
}

func (h *SecurityHandler) DeleteWhitelist(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	if err := h.service.DeleteWhitelist(c.Request.Context(), c.Param("entryId")); err != nil {
		writeSecurityError(c, err)
		return
	}
	h.record(c, principal, "security.whitelist.delete", "", c.Param("entryId"), "deleted")
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func guardNoteOr(note, fallback string) string {
	if note != "" {
		return note
	}
	return fallback
}
