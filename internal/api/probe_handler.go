package api

import (
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/probe"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// ProbeHandler serves synthetic monitoring (拨测). Every route is admin-only.
type ProbeHandler struct {
	service *probe.Service
	audit   *audit.Service
}

func NewProbeHandler(service *probe.Service, auditService *audit.Service) *ProbeHandler {
	return &ProbeHandler{service: service, audit: auditService}
}

func RegisterProbeRoutes(group *gin.RouterGroup, handler *ProbeHandler) {
	group.GET(generated.GinPath("probe.nodes"), handler.Nodes)
	group.POST(generated.GinPath("probe.test"), handler.Test)
	group.GET(generated.GinPath("probe.checks"), handler.Checks)
	group.POST(generated.GinPath("probe.checkCreate"), handler.Save)
	group.GET(generated.GinPath("probe.check"), handler.Check)
	group.PUT(generated.GinPath("probe.checkUpdate"), handler.Save)
	group.DELETE(generated.GinPath("probe.checkDelete"), handler.Delete)
	group.POST(generated.GinPath("probe.checkRun"), handler.Run)
	group.POST(generated.GinPath("probe.checksBatch"), handler.Batch)
	group.GET(generated.GinPath("probe.settings"), handler.Settings)
	group.PUT(generated.GinPath("probe.settingsUpdate"), handler.SaveSettings)
	group.GET(generated.GinPath("probe.quota"), handler.Quota)
	group.GET(generated.GinPath("probe.hostLines"), handler.HostLines)
	group.POST(generated.GinPath("probe.hostLinesSetup"), handler.SetupHostLines)
	group.GET(generated.GinPath("probe.alerts"), handler.Alerts)
	group.GET(generated.GinPath("probe.sla"), handler.SLA)
	group.POST(generated.GinPath("probe.block"), handler.Block)
	group.GET(generated.GinPath("probe.statusPages"), handler.StatusPages)
	group.POST(generated.GinPath("probe.statusPageCreate"), handler.SaveStatusPage)
	group.PUT(generated.GinPath("probe.statusPageUpdate"), handler.SaveStatusPage)
	group.DELETE(generated.GinPath("probe.statusPageDelete"), handler.DeleteStatusPage)
	group.GET("/probe/map", handler.Map)
	group.PUT("/probe/map/locations/:nodeId", handler.SetLocation)
}

// Map serves the global map: nodes, check targets and the latest results.
func (h *ProbeHandler) Map(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	view, err := h.service.Map(c.Request.Context(), c.Query("locate"))
	if err != nil {
		writeProbeError(c, err)
		return
	}
	writeLargeJSON(c, http.StatusOK, gin.H{"success": true, "map": view})
}

// SetLocation pins a node on the map ({lat, lon, place}) or clears the pin
// ({"clear": true}).
func (h *ProbeHandler) SetLocation(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		Lat   float64 `json:"lat"`
		Lon   float64 `json:"lon"`
		Place string  `json:"place"`
		Clear bool    `json:"clear"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	var point *probe.GeoPoint
	if !input.Clear {
		point = &probe.GeoPoint{Lat: input.Lat, Lon: input.Lon, Place: input.Place}
	}
	if err := h.service.SetNodeLocation(c.Request.Context(), c.Param("nodeId"), point); err != nil {
		writeProbeError(c, err)
		return
	}
	h.record(c, principal, "probe.map.location", c.Param("nodeId"))
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *ProbeHandler) ready(c *gin.Context) (server.Principal, bool) {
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
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "probe service unavailable"})
		return server.Principal{}, false
	}
	return principal, true
}

func writeProbeError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, probe.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, probe.ErrInvalid), errors.Is(err, probe.ErrBlocked):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	default:
		writeServiceError(c, err)
	}
}

func (h *ProbeHandler) record(c *gin.Context, principal server.Principal, action, target string) {
	audit.RecordBestEffort(c.Request.Context(), h.audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: action, Target: target, Outcome: "success"})
}

func (h *ProbeHandler) Nodes(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "nodes": h.service.Nodes(c.Request.Context())})
}

func (h *ProbeHandler) Test(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	var input struct {
		Spec  probe.Spec `json:"spec"`
		Nodes []string   `json:"nodes"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	results, summary, err := h.service.Test(c.Request.Context(), input.Spec, input.Nodes)
	if err != nil {
		writeProbeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "results": results, "summary": summary})
}

func (h *ProbeHandler) Checks(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	checks, err := h.service.List(c.Request.Context())
	if err != nil {
		writeProbeError(c, err)
		return
	}
	incidents, err := h.service.Store.Incidents(c.Request.Context(), "", 30)
	if err != nil {
		writeProbeError(c, err)
		return
	}
	writeLargeJSON(c, http.StatusOK, gin.H{"success": true, "checks": checks, "incidents": incidents})
}

func (h *ProbeHandler) HostLines(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	lines, err := h.service.HostLines(c.Request.Context())
	if err != nil {
		writeProbeError(c, err)
		return
	}
	writeLargeJSON(c, http.StatusOK, gin.H{"success": true, "lines": lines})
}

// SetupHostLines picks the best carrier targets for a node and watches them.
func (h *ProbeHandler) SetupHostLines(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	nodeID := c.Param("nodeId")
	choices, err := h.service.SetupCarrierLines(c.Request.Context(), nodeID)
	if err != nil {
		writeProbeError(c, err)
		return
	}
	h.record(c, principal, "probe.lines.setup", nodeID)
	c.JSON(http.StatusOK, gin.H{"success": true, "choices": choices})
}

func (h *ProbeHandler) Check(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	detail, err := h.service.Detail(c.Request.Context(), c.Param("checkId"), c.Query("range"))
	if err != nil {
		writeProbeError(c, err)
		return
	}
	writeLargeJSON(c, http.StatusOK, gin.H{"success": true, "detail": detail})
}

func (h *ProbeHandler) Save(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		Name        string         `json:"name"`
		Spec        probe.Spec     `json:"spec"`
		Nodes       []string       `json:"nodes"`
		Interval    int            `json:"interval"`
		Rules       probe.Rules    `json:"rules"`
		Enabled     *bool          `json:"enabled"`
		MutedUntil  string         `json:"mutedUntil"`
		EndAt       string         `json:"endAt"`
		Site        string         `json:"site"`
		Maintenance []probe.Window `json:"maintenance"`
		Tags        []string       `json:"tags"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	check := probe.Check{ID: c.Param("checkId"), Name: input.Name, Spec: input.Spec, Nodes: input.Nodes, Interval: input.Interval, Rules: input.Rules, Enabled: input.Enabled == nil || *input.Enabled, Site: input.Site, Maintenance: input.Maintenance, Tags: input.Tags}
	if input.MutedUntil != "" {
		muted, err := time.Parse(time.RFC3339, input.MutedUntil)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "mutedUntil must be RFC3339"})
			return
		}
		check.MutedUntil = &muted
	}
	if input.EndAt != "" {
		end, err := time.Parse(time.RFC3339, input.EndAt)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "endAt must be RFC3339"})
			return
		}
		check.EndAt = &end
	}
	saved, err := h.service.Save(c.Request.Context(), check)
	if err != nil {
		writeProbeError(c, err)
		return
	}
	action := "probe.check.update"
	if check.ID == "" {
		action = "probe.check.create"
	}
	h.record(c, principal, action, saved.Name+" "+saved.Spec.Target)
	c.JSON(http.StatusOK, gin.H{"success": true, "check": saved})
}

func (h *ProbeHandler) Batch(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input probe.BatchInput
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid batch request"})
		return
	}
	affected, err := h.service.BatchAction(c.Request.Context(), input)
	if err != nil {
		writeProbeError(c, err)
		return
	}
	h.record(c, principal, "probe.batch."+input.Action, strconv.Itoa(affected))
	c.JSON(http.StatusOK, gin.H{"success": true, "affected": affected})
}

func (h *ProbeHandler) Delete(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	if err := h.service.Delete(c.Request.Context(), c.Param("checkId")); err != nil {
		writeProbeError(c, err)
		return
	}
	h.record(c, principal, "probe.check.delete", c.Param("checkId"))
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *ProbeHandler) Run(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	check, err := h.service.RunNow(c.Request.Context(), c.Param("checkId"))
	if err != nil {
		writeProbeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "check": check})
}

func (h *ProbeHandler) Settings(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": h.service.Settings(c.Request.Context())})
}

func (h *ProbeHandler) SaveSettings(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		PublicNodes *bool   `json:"publicNodes"`
		Token       *string `json:"token"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	settings, err := h.service.SaveSettings(c.Request.Context(), input.PublicNodes, input.Token)
	if err != nil {
		writeProbeError(c, err)
		return
	}
	h.record(c, principal, "probe.settings.update", "public nodes")
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": settings})
}

func (h *ProbeHandler) Quota(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	quota, err := h.service.PublicQuota(c.Request.Context())
	if err != nil {
		// Not this request's failure: the settings page says why it has no number.
		c.JSON(http.StatusOK, gin.H{"success": true, "quota": nil, "unavailable": "公共节点服务暂时无法访问 / the public probe service cannot be reached"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "quota": quota})
}

// SLA is the monthly availability report (?month=2026-10).
func (h *ProbeHandler) SLA(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	report, err := h.service.SLAReport(c.Request.Context(), c.Query("month"))
	if err != nil {
		writeProbeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "report": report})
}

func (h *ProbeHandler) Alerts(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	alerts, err := h.service.Alerts(c.Request.Context(), c.Query("checkId"), limit)
	if err != nil {
		writeProbeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "alerts": alerts})
}

func (h *ProbeHandler) Block(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	var input struct {
		Target string `json:"target"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	report, err := h.service.Block(c.Request.Context(), input.Target)
	if err != nil {
		writeProbeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "report": report})
}

func (h *ProbeHandler) StatusPages(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	pages, err := h.service.StatusPages(c.Request.Context())
	if err != nil {
		writeProbeError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "pages": pages})
}

func (h *ProbeHandler) SaveStatusPage(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	var input struct {
		Title       string   `json:"title"`
		Description string   `json:"description"`
		Checks      []string `json:"checks"`
		ShowTargets bool     `json:"showTargets"`
		Enabled     *bool    `json:"enabled"`
		Rotate      bool     `json:"rotate"`
		// Notices replace the page's announcements; absent keeps them.
		Notices []probe.Notice `json:"notices"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	page := probe.StatusPage{ID: c.Param("pageId"), Title: input.Title, Description: input.Description, Checks: input.Checks, ShowTargets: input.ShowTargets, Enabled: input.Enabled == nil || *input.Enabled, Notices: input.Notices}
	saved, err := h.service.SaveStatusPage(c.Request.Context(), page, input.Rotate)
	if err != nil {
		writeProbeError(c, err)
		return
	}
	action := "probe.status_page.update"
	switch {
	case page.ID == "":
		action = "probe.status_page.create"
	case input.Rotate:
		action = "probe.status_page.rotate"
	}
	h.record(c, principal, action, saved.Title)
	c.JSON(http.StatusOK, gin.H{"success": true, "page": saved})
}

func (h *ProbeHandler) DeleteStatusPage(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	if err := h.service.DeleteStatusPage(c.Request.Context(), c.Param("pageId")); err != nil {
		writeProbeError(c, err)
		return
	}
	h.record(c, principal, "probe.status_page.delete", c.Param("pageId"))
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// requestHostName is a request's Host without its port.
func requestHostName(host string) string {
	if name, _, err := net.SplitHostPort(host); err == nil {
		return strings.TrimSuffix(name, ".")
	}
	return strings.TrimSuffix(host, ".")
}
