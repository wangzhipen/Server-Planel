package api

import (
	"errors"
	"log"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auditcase"
	"github.com/dapenginfo/server-panel-v4/internal/auditreport"
	"github.com/dapenginfo/server-panel-v4/internal/auditrules"
	"github.com/dapenginfo/server-panel-v4/internal/docgen"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// AuditDetectHandler serves the detection rules and findings,
// investigations with their evidence packages, the weekly audit report and
// the 等保 evidence pack (log audit LA4).
type AuditDetectHandler struct {
	Rules *auditrules.Engine
	Cases *auditcase.Store
	Audit *audit.Service
	// Deps is what the documents read.
	Deps auditreport.Deps
	// VisibleHosts lists the hosts a non-admin user may see.
	VisibleHosts func(user hosts.User) []string
	// SendReport sends the weekly report through the notification channels.
	SendReport func(c *gin.Context) error
	// Changed hears that investigations changed (their legal holds, LA5).
	Changed func()
}

func (h *AuditDetectHandler) changed() {
	if h.Changed != nil {
		h.Changed()
	}
}

// reader admits administrators and auditors (read-only routes).
func (h *AuditDetectHandler) reader(c *gin.Context) (server.Principal, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if ok && principal.Role == hosts.RoleAuditor {
		return principal, true
	}
	return h.admin(c)
}

func RegisterAuditDetectRoutes(group *gin.RouterGroup, handler *AuditDetectHandler) {
	group.GET(generated.GinPath("auditdetect.rules"), handler.RulesGet)
	group.PUT(generated.GinPath("auditdetect.rules.update"), handler.RulesUpdate)
	group.GET(generated.GinPath("auditdetect.findings"), handler.Findings)
	group.GET(generated.GinPath("auditcase.list"), handler.List)
	group.POST(generated.GinPath("auditcase.create"), handler.Create)
	group.GET(generated.GinPath("auditcase.get"), handler.Get)
	group.PUT(generated.GinPath("auditcase.update"), handler.Update)
	group.POST(generated.GinPath("auditcase.items.add"), handler.AddItems)
	group.DELETE(generated.GinPath("auditcase.items.remove"), handler.RemoveItem)
	group.GET(generated.GinPath("auditcase.evidence"), handler.Evidence)
	group.POST(generated.GinPath("auditcase.verify"), handler.Verify)
	group.GET(generated.GinPath("auditreport.weekly"), handler.Weekly)
	group.GET(generated.GinPath("auditreport.weekly.html"), handler.WeeklyHTML)
	group.POST(generated.GinPath("auditreport.send"), handler.Send)
	group.GET(generated.GinPath("auditreport.compliance"), handler.Compliance)
}

func unavailable(c *gin.Context, what string) {
	c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": what + " unavailable"})
}

func (h *AuditDetectHandler) rulesReady(c *gin.Context) (hosts.User, bool) {
	actor, ok := actorFromContext(c)
	if !ok {
		return actor, false
	}
	if h == nil || h.Rules == nil {
		unavailable(c, "detection rules")
		return actor, false
	}
	return actor, true
}

// admin admits administrators only.
func (h *AuditDetectHandler) admin(c *gin.Context) (server.Principal, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return principal, false
	}
	if principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "administrator access is required"})
		return principal, false
	}
	return principal, true
}

func (h *AuditDetectHandler) record(c *gin.Context, who server.Principal, action, target, message string) {
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: who.ID, Username: who.Username, Role: who.Role, Action: action, Target: target, Outcome: "success", Message: message})
}

func (h *AuditDetectHandler) rulesResponse(c *gin.Context, config auditrules.Config) {
	c.JSON(http.StatusOK, gin.H{"success": true, "rules": auditrules.Rules, "config": config})
}

// RulesGet lists the rules with their settings.
func (h *AuditDetectHandler) RulesGet(c *gin.Context) {
	if _, ok := h.rulesReady(c); !ok {
		return
	}
	config, err := h.Rules.Config(c.Request.Context())
	if err != nil {
		unavailable(c, "detection rules")
		return
	}
	h.rulesResponse(c, config)
}

// RulesUpdate changes rule switches and thresholds (administrators).
func (h *AuditDetectHandler) RulesUpdate(c *gin.Context) {
	if _, ok := h.rulesReady(c); !ok {
		return
	}
	who, ok := h.admin(c)
	if !ok {
		return
	}
	var input auditrules.Config
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid rule settings"})
		return
	}
	saved, err := h.Rules.SaveConfig(c.Request.Context(), input)
	if err != nil {
		if errors.Is(err, auditrules.ErrInvalid) {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "a rule setting is out of range"})
			return
		}
		unavailable(c, "detection rules")
		return
	}
	off := []string{}
	for _, rule := range auditrules.Rules {
		if !saved.Rules[rule.ID].Enabled {
			off = append(off, rule.ID)
		}
	}
	message := "all rules on"
	if len(off) > 0 {
		message = "off: " + strings.Join(off, ", ")
	}
	h.record(c, who, "audit.rules", "detection-rules", message+"; weekly report "+strconv.FormatBool(saved.WeeklyReport))
	h.rulesResponse(c, saved)
}

// Findings lists rule hits: ?days= (1–90, default 7) ?rule= ?route=
// ?open=1 ?hosts=.
func (h *AuditDetectHandler) Findings(c *gin.Context) {
	actor, ok := h.rulesReady(c)
	if !ok {
		return
	}
	days, _ := strconv.Atoi(c.Query("days"))
	if days < 1 || days > 90 {
		days = 7
	}
	filter := auditrules.Filter{Since: time.Now().Add(-time.Duration(days) * 24 * time.Hour), Rule: c.Query("rule"), Route: c.Query("route"), Open: c.Query("open") == "1", Limit: 500}
	named := splitList(c, "hosts")
	if !hosts.SeesAudit(actor.Role) {
		visible := []string{}
		if h.VisibleHosts != nil {
			visible = append(visible, h.VisibleHosts(actor)...)
		}
		allowed := map[string]bool{}
		for _, id := range visible {
			allowed[id] = true
		}
		filter.HostIDs = []string{}
		if len(named) == 0 {
			filter.HostIDs = visible
		}
		for _, id := range named {
			if allowed[id] {
				filter.HostIDs = append(filter.HostIDs, id)
			}
		}
	} else if len(named) > 0 {
		filter.HostIDs = named
	}
	findings, err := h.Rules.Findings(c.Request.Context(), filter)
	if err != nil {
		unavailable(c, "detection rules")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "findings": findings})
}

func (h *AuditDetectHandler) casesReady(c *gin.Context) (server.Principal, bool) {
	return h.casesFor(c, h.admin)
}

// casesRead admits auditors too.
func (h *AuditDetectHandler) casesRead(c *gin.Context) (server.Principal, bool) {
	return h.casesFor(c, h.reader)
}

func (h *AuditDetectHandler) casesFor(c *gin.Context, gate func(*gin.Context) (server.Principal, bool)) (server.Principal, bool) {
	who, ok := gate(c)
	if !ok {
		return who, false
	}
	if h == nil || h.Cases == nil {
		unavailable(c, "investigations")
		return who, false
	}
	return who, true
}

func (h *AuditDetectHandler) caseError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, auditcase.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "investigation needs a name and a time range of up to a year"})
	case errors.Is(err, auditcase.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "investigation not found"})
	default:
		unavailable(c, "investigations")
	}
}

// List lists investigations.
func (h *AuditDetectHandler) List(c *gin.Context) {
	if _, ok := h.casesRead(c); !ok {
		return
	}
	list, err := h.Cases.List(c.Request.Context())
	if err != nil {
		h.caseError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "investigations": list})
}

func (h *AuditDetectHandler) one(c *gin.Context, item auditcase.Investigation, err error) {
	if err != nil {
		h.caseError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "investigation": item})
}

// Create starts an investigation.
func (h *AuditDetectHandler) Create(c *gin.Context) {
	who, ok := h.casesReady(c)
	if !ok {
		return
	}
	var input auditcase.Input
	if err := c.ShouldBindJSON(&input); err != nil {
		h.caseError(c, auditcase.ErrInvalid)
		return
	}
	item, err := h.Cases.Create(c.Request.Context(), input, who.Username)
	if err == nil {
		h.record(c, who, "audit.investigation.create", item.ID, item.Name)
		h.changed()
	}
	h.one(c, item, err)
}

// Get returns one investigation with its events.
func (h *AuditDetectHandler) Get(c *gin.Context) {
	if _, ok := h.casesRead(c); !ok {
		return
	}
	item, err := h.Cases.Get(c.Request.Context(), c.Param("investigationId"))
	h.one(c, item, err)
}

// Update renames, re-scopes, closes or reopens an investigation.
func (h *AuditDetectHandler) Update(c *gin.Context) {
	who, ok := h.casesReady(c)
	if !ok {
		return
	}
	var input auditcase.Input
	if err := c.ShouldBindJSON(&input); err != nil {
		h.caseError(c, auditcase.ErrInvalid)
		return
	}
	item, err := h.Cases.Update(c.Request.Context(), c.Param("investigationId"), input)
	if err == nil {
		h.changed()
	}
	if err == nil {
		message := item.Name
		if input.Closed != nil {
			message += map[bool]string{true: " (closed)", false: " (reopened)"}[*input.Closed]
		}
		h.record(c, who, "audit.investigation.update", item.ID, message)
	}
	h.one(c, item, err)
}

// AddItems adds timeline events to an investigation.
func (h *AuditDetectHandler) AddItems(c *gin.Context) {
	who, ok := h.casesReady(c)
	if !ok {
		return
	}
	var input struct {
		Items []auditcase.Item `json:"items"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		h.caseError(c, auditcase.ErrInvalid)
		return
	}
	item, err := h.Cases.AddItems(c.Request.Context(), c.Param("investigationId"), input.Items, who.Username)
	if err == nil {
		h.changed()
	}
	if err == nil {
		h.record(c, who, "audit.investigation.items", item.ID, "added "+strconv.Itoa(len(input.Items))+" event(s)")
	}
	h.one(c, item, err)
}

// RemoveItem takes an event out of an investigation.
func (h *AuditDetectHandler) RemoveItem(c *gin.Context) {
	who, ok := h.casesReady(c)
	if !ok {
		return
	}
	item, err := h.Cases.RemoveItem(c.Request.Context(), c.Param("investigationId"), c.Param("itemId"))
	if err == nil {
		h.changed()
	}
	if err == nil {
		h.record(c, who, "audit.investigation.items", item.ID, "removed an event")
	}
	h.one(c, item, err)
}

func attachment(c *gin.Context, name, contentType string) {
	c.Header("Content-Type", contentType)
	c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	c.Header("Cache-Control", "no-store")
	c.Status(http.StatusOK)
}

// Evidence streams an investigation's signed evidence package.
func (h *AuditDetectHandler) Evidence(c *gin.Context) {
	who, ok := h.casesRead(c)
	if !ok {
		return
	}
	item, err := h.Cases.Get(c.Request.Context(), c.Param("investigationId"))
	if err != nil {
		h.caseError(c, err)
		return
	}
	h.record(c, who, "audit.export", "investigation:"+item.ID, item.Name)
	shortID := item.ID
	if len(shortID) > 8 {
		shortID = shortID[:8]
	}
	attachment(c, "evidence-"+time.Now().Format("20060102-150405")+"-"+shortID+".zip", "application/zip")
	if err := auditreport.WriteInvestigation(c.Request.Context(), c.Writer, h.Deps, item, who.Username); err != nil {
		log.Printf("evidence package %s: %v", item.ID, err)
	}
}

// maxUpload bounds an uploaded package.
const maxUpload = 256 << 20

// Verify checks an uploaded evidence or compliance package (form field
// "file").
func (h *AuditDetectHandler) Verify(c *gin.Context) {
	if _, ok := h.reader(c); !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxUpload)
	header, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "choose a package to check"})
		return
	}
	file, err := header.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "the package could not be read"})
		return
	}
	defer file.Close()
	check, err := auditcase.Verify(file, header.Size, h.Deps.Key)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "this is not an evidence package from the panel"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "check": check})
}

func reportDays(c *gin.Context) int {
	days, _ := strconv.Atoi(c.Query("days"))
	if days < 1 || days > 31 {
		days = 7
	}
	return days
}

// Weekly returns the audit report for the last ?days= (1–31, default 7).
func (h *AuditDetectHandler) Weekly(c *gin.Context) {
	if _, ok := h.reader(c); !ok {
		return
	}
	report, err := auditreport.BuildWeekly(c.Request.Context(), h.Deps, reportDays(c))
	if err != nil {
		unavailable(c, "audit report")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "report": report})
}

// WeeklyHTML returns the report as a printable page (?lang=en for English).
func (h *AuditDetectHandler) WeeklyHTML(c *gin.Context) {
	who, ok := h.reader(c)
	if !ok {
		return
	}
	h.record(c, who, "audit.export", "weekly-report", "")
	report, err := auditreport.BuildWeekly(c.Request.Context(), h.Deps, reportDays(c))
	if err != nil {
		unavailable(c, "audit report")
		return
	}
	language := docgen.Chinese
	if c.Query("lang") == "en" {
		language = docgen.English
	}
	attachment(c, "audit-report-"+time.Now().Format("20060102")+".html", "text/html; charset=utf-8")
	_, _ = c.Writer.WriteString(docgen.HTML(auditreport.WeeklyDocument(report, language)))
}

// Send sends the report through the notification channels now.
func (h *AuditDetectHandler) Send(c *gin.Context) {
	who, ok := h.admin(c)
	if !ok {
		return
	}
	if h.SendReport == nil {
		unavailable(c, "notifications")
		return
	}
	if err := h.SendReport(c); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "the report could not be sent"})
		return
	}
	h.record(c, who, "audit.report.send", "weekly-audit-report", "sent by hand")
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// Compliance streams the 等保 evidence pack.
func (h *AuditDetectHandler) Compliance(c *gin.Context) {
	who, ok := h.reader(c)
	if !ok {
		return
	}
	h.record(c, who, "audit.export", "compliance-pack", "")
	attachment(c, "mlps-audit-evidence-"+time.Now().Format("20060102-150405")+".zip", "application/zip")
	if err := auditreport.WriteCompliance(c.Request.Context(), c.Writer, h.Deps, who.Username); err != nil {
		log.Printf("compliance pack: %v", err)
	}
}
