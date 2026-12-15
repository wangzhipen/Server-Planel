package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auditexport"
	"github.com/dapenginfo/server-panel-v4/internal/auditholds"
	"github.com/dapenginfo/server-panel-v4/internal/auditseal"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// AuditKeepHandler serves what protects the audit records (log audit LA5):
// the audit health check, daily seals, legal holds, the export to SIEMs and
// the archive of log segments. Administrators change them; auditors read.
type AuditKeepHandler struct {
	Holds   *auditholds.Store
	Seals   *auditseal.Sealer
	Archive *auditseal.Archiver
	Export  *auditexport.Exporter
	Audit   *audit.Service
	// Key checks uploaded seal files.
	Key []byte
	// Health builds the audit health (full: walk every chain now).
	Health func(ctx context.Context, full bool) (any, error)
	// HoldChanged tells every administrator about a hold placed or released.
	HoldChanged func(ctx context.Context, who server.Principal, hold auditholds.Hold, released bool)
	// Targets lists the offsite targets (archive destination choices).
	Targets  func(ctx context.Context) ([]auditseal.Target, error)
	HostName func(id string) string
}

func RegisterAuditKeepRoutes(group *gin.RouterGroup, handler *AuditKeepHandler) {
	group.GET(generated.GinPath("auditkeep.hotspots"), handler.Hotspots)
	group.GET(generated.GinPath("auditkeep.health"), handler.HealthGet)
	group.POST(generated.GinPath("auditkeep.health.run"), handler.HealthRun)
	group.GET(generated.GinPath("auditkeep.seals"), handler.SealList)
	group.POST(generated.GinPath("auditkeep.seals.run"), handler.SealRun)
	group.GET(generated.GinPath("auditkeep.seal.download"), handler.SealDownload)
	group.POST(generated.GinPath("auditkeep.seal.verify"), handler.SealVerify)
	group.GET(generated.GinPath("auditkeep.holds"), handler.HoldList)
	group.POST(generated.GinPath("auditkeep.holds.create"), handler.HoldCreate)
	group.POST(generated.GinPath("auditkeep.holds.release"), handler.HoldRelease)
	group.GET(generated.GinPath("auditkeep.export"), handler.ExportGet)
	group.PUT(generated.GinPath("auditkeep.export.update"), handler.ExportUpdate)
	group.POST(generated.GinPath("auditkeep.export.test"), handler.ExportTest)
	group.GET(generated.GinPath("auditkeep.archives"), handler.ArchiveList)
	group.POST(generated.GinPath("auditkeep.archives.import"), handler.ArchiveImport)
}

// gate admits administrators, and auditors when read is set.
func (h *AuditKeepHandler) gate(c *gin.Context, read bool) (server.Principal, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return principal, false
	}
	if principal.Role == "admin" || read && principal.Role == hosts.RoleAuditor {
		if h == nil {
			unavailable(c, "audit protection")
			return principal, false
		}
		return principal, true
	}
	c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "administrator access is required"})
	return principal, false
}

func (h *AuditKeepHandler) record(c *gin.Context, who server.Principal, action, target, message string) {
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: who.ID, Username: who.Username, Role: who.Role, Action: action, Target: target, Outcome: "success", Message: message})
}

// ---- health ----

func (h *AuditKeepHandler) health(c *gin.Context, full bool) {
	if _, ok := h.gate(c, true); !ok {
		return
	}
	if h.Health == nil {
		unavailable(c, "audit health")
		return
	}
	value, err := h.Health(c.Request.Context(), full)
	if err != nil {
		unavailable(c, "audit health")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "health": value})
}

// Hotspots groups the failures of the last days (?days=1..90, default 7) so
// the problems that keep happening stand out: what failed, why, how often and
// where, background engines included.
func (h *AuditKeepHandler) Hotspots(c *gin.Context) {
	if _, ok := h.gate(c, true); !ok {
		return
	}
	if h.Audit == nil {
		unavailable(c, "audit")
		return
	}
	days, _ := strconv.Atoi(c.Query("days"))
	value, err := h.Audit.Hotspots(c.Request.Context(), days, h.HostName)
	if err != nil {
		unavailable(c, "audit")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "hotspots": value})
}

// HealthGet returns the last full check with its quick parts refreshed.
func (h *AuditKeepHandler) HealthGet(c *gin.Context) { h.health(c, false) }

// HealthRun checks every chain, seal and offsite copy now.
func (h *AuditKeepHandler) HealthRun(c *gin.Context) { h.health(c, true) }

// ---- seals ----

func (h *AuditKeepHandler) sealsReady(c *gin.Context, read bool) (server.Principal, bool) {
	who, ok := h.gate(c, read)
	if ok && h.Seals == nil {
		unavailable(c, "seals")
		return who, false
	}
	return who, ok
}

// SealList lists the newest seals.
func (h *AuditKeepHandler) SealList(c *gin.Context) {
	if _, ok := h.sealsReady(c, true); !ok {
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	list, err := h.Seals.List(c.Request.Context(), limit)
	if err != nil {
		unavailable(c, "seals")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "seals": list})
}

// SealRun seals the days that are due now and retries failed copies.
func (h *AuditKeepHandler) SealRun(c *gin.Context) {
	who, ok := h.sealsReady(c, false)
	if !ok {
		return
	}
	h.Seals.Pass(c.Request.Context())
	h.record(c, who, "audit.seal.run", "audit-seals", "")
	h.SealList(c)
}

// SealDownload sends one seal file.
func (h *AuditKeepHandler) SealDownload(c *gin.Context) {
	who, ok := h.sealsReady(c, true)
	if !ok {
		return
	}
	item, err := h.Seals.Get(c.Request.Context(), c.Param("day"))
	if errors.Is(err, auditseal.ErrNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "seal not found"})
		return
	}
	if err != nil {
		unavailable(c, "seals")
		return
	}
	h.record(c, who, audit.ActionExport, "seal:"+item.Day, "")
	attachment(c, "audit-seal-"+item.Day+".json", "application/json")
	_, _ = c.Writer.Write(item.Envelope)
}

// SealVerify checks a seal file someone kept (form field "file") against
// the panel key and the seal the panel holds for that day.
func (h *AuditKeepHandler) SealVerify(c *gin.Context) {
	if _, ok := h.sealsReady(c, true); !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<20)
	header, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "choose a seal file"})
		return
	}
	file, err := header.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "the file could not be read"})
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 16<<20))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "the file could not be read"})
		return
	}
	record, signed := auditseal.VerifyFile(h.Key, data)
	if record.Format != auditseal.Format {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "this is not a seal file from the panel"})
		return
	}
	matches := false
	stored := false
	if item, err := h.Seals.Get(c.Request.Context(), record.Day); err == nil {
		stored = true
		recordStored, storedSigned := auditseal.VerifyFile(h.Key, item.Envelope)
		matches = signed && storedSigned && sealRecordsEqual(recordStored, record)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "check": gin.H{"day": record.Day, "signature": map[bool]string{true: "valid", false: "invalid"}[signed], "stored": stored, "matches": matches, "hosts": len(record.Hosts), "segments": len(record.Segments), "sealedAt": record.SealedAt}})
}

func sealRecordsEqual(a, b auditseal.Record) bool {
	if a.Format != b.Format || a.Day != b.Day || !a.SealedAt.Equal(b.SealedAt) || a.Panel != b.Panel || a.Previous != b.Previous {
		return false
	}
	if len(a.Hosts) != len(b.Hosts) || len(a.Segments) != len(b.Segments) {
		return false
	}
	for i := range a.Hosts {
		if a.Hosts[i] != b.Hosts[i] {
			return false
		}
	}
	for i := range a.Segments {
		if a.Segments[i] != b.Segments[i] {
			return false
		}
	}
	return true
}

// ---- holds ----

func (h *AuditKeepHandler) holdsReady(c *gin.Context, read bool) (server.Principal, bool) {
	who, ok := h.gate(c, read)
	if ok && h.Holds == nil {
		unavailable(c, "legal holds")
		return who, false
	}
	return who, ok
}

type holdView struct {
	auditholds.Hold
	Hosts  []hostRefView `json:"hosts"`
	Active bool          `json:"active"`
}

type hostRefView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (h *AuditKeepHandler) view(item auditholds.Hold) holdView {
	out := holdView{Hold: item, Hosts: []hostRefView{}, Active: item.Active()}
	for _, id := range item.HostIDs {
		name := id
		if h.HostName != nil {
			name = h.HostName(id)
		}
		out.Hosts = append(out.Hosts, hostRefView{ID: id, Name: name})
	}
	return out
}

// HoldList lists holds (?released=1 includes released ones).
func (h *AuditKeepHandler) HoldList(c *gin.Context) {
	if _, ok := h.holdsReady(c, true); !ok {
		return
	}
	list, err := h.Holds.List(c.Request.Context(), c.Query("released") == "1")
	if err != nil {
		unavailable(c, "legal holds")
		return
	}
	out := make([]holdView, 0, len(list))
	for _, item := range list {
		out = append(out, h.view(item))
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "holds": out})
}

// HoldCreate places a hold.
func (h *AuditKeepHandler) HoldCreate(c *gin.Context) {
	who, ok := h.holdsReady(c, false)
	if !ok {
		return
	}
	var input auditholds.Input
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "a hold needs a name and a start time"})
		return
	}
	item, err := h.Holds.Create(c.Request.Context(), input, who.Username)
	if errors.Is(err, auditholds.ErrInvalid) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "a hold needs a name, a start and an end after it, and at most 50 hosts"})
		return
	}
	if err != nil {
		unavailable(c, "legal holds")
		return
	}
	h.record(c, who, "audit.hold.create", item.ID, item.Name+" "+strings.Join(item.HostIDs, ",")+" "+item.From.Format(time.RFC3339))
	if h.HoldChanged != nil {
		h.HoldChanged(c.Request.Context(), who, item, false)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "hold": h.view(item)})
}

// HoldRelease ends a hold (body: {"note": "..."}).
func (h *AuditKeepHandler) HoldRelease(c *gin.Context) {
	who, ok := h.holdsReady(c, false)
	if !ok {
		return
	}
	var input struct {
		Note string `json:"note"`
	}
	_ = c.ShouldBindJSON(&input)
	id := c.Param("holdId")
	if strings.HasPrefix(id, "case:") {
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "investigation_hold", "message": "close the investigation to release its hold"})
		return
	}
	item, err := h.Holds.Release(c.Request.Context(), id, who.Username, input.Note)
	if errors.Is(err, auditholds.ErrNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "hold not found"})
		return
	}
	if err != nil {
		unavailable(c, "legal holds")
		return
	}
	h.record(c, who, "audit.hold.release", item.ID, item.Name+": "+item.ReleaseNote)
	if h.HoldChanged != nil {
		h.HoldChanged(c.Request.Context(), who, item, true)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "hold": h.view(item)})
}

// ---- export ----

func (h *AuditKeepHandler) exportReady(c *gin.Context, read bool) (server.Principal, bool) {
	who, ok := h.gate(c, read)
	if ok && h.Export == nil {
		unavailable(c, "export")
		return who, false
	}
	return who, ok
}

func (h *AuditKeepHandler) exportResponse(c *gin.Context, settings auditexport.Settings) {
	targets := []auditseal.Target{}
	if h.Targets != nil {
		if list, err := h.Targets(c.Request.Context()); err == nil {
			targets = list
		}
	}
	options := make([]gin.H, 0, len(targets))
	for _, target := range targets {
		options = append(options, gin.H{"id": target.ID, "name": target.Name})
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": settings, "status": h.Export.Statuses(c.Request.Context()), "targets": options})
}

// ExportGet returns the export and archive settings with how they do.
func (h *AuditKeepHandler) ExportGet(c *gin.Context) {
	if _, ok := h.exportReady(c, true); !ok {
		return
	}
	settings, err := h.Export.Settings(c.Request.Context())
	if err != nil {
		unavailable(c, "export")
		return
	}
	h.exportResponse(c, settings)
}

// ExportUpdate saves the export and archive settings.
func (h *AuditKeepHandler) ExportUpdate(c *gin.Context) {
	who, ok := h.exportReady(c, false)
	if !ok {
		return
	}
	var input auditexport.Settings
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid export settings"})
		return
	}
	saved, err := h.Export.SaveSettings(c.Request.Context(), input)
	if errors.Is(err, auditexport.ErrInvalid) || errors.Is(err, auditexport.ErrUnavailable) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err != nil {
		unavailable(c, "export")
		return
	}
	h.record(c, who, "audit.export.settings", "audit-export", "syslog="+strconv.FormatBool(saved.Syslog.Enabled)+" webhook="+strconv.FormatBool(saved.Webhook.Enabled)+" archive="+strconv.FormatBool(saved.Archive.Enabled)+" offsiteEvents="+strconv.FormatBool(saved.PushEvents))
	h.exportResponse(c, saved)
}

// ExportTest sends a test event (body: {"destination": "syslog"|"webhook"}).
func (h *AuditKeepHandler) ExportTest(c *gin.Context) {
	who, ok := h.exportReady(c, false)
	if !ok {
		return
	}
	var input struct {
		Destination string `json:"destination"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || (input.Destination != auditexport.Syslog && input.Destination != auditexport.Webhook) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "choose syslog or webhook"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	err := h.Export.Test(ctx, input.Destination)
	outcome := "success"
	if err != nil {
		outcome = "failed"
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: who.ID, Username: who.Username, Role: who.Role, Action: "audit.export.test", Target: input.Destination, Outcome: outcome})
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// ---- archive ----

func (h *AuditKeepHandler) archiveReady(c *gin.Context, read bool) (server.Principal, bool) {
	who, ok := h.gate(c, read)
	if ok && h.Archive == nil {
		unavailable(c, "log archive")
		return who, false
	}
	return who, ok
}

type archiveView struct {
	auditseal.Archived
	Host string `json:"host"`
}

// ArchiveList lists archived segments (?hostId= ?from= ?to=).
func (h *AuditKeepHandler) ArchiveList(c *gin.Context) {
	if _, ok := h.archiveReady(c, true); !ok {
		return
	}
	list, err := h.Archive.List(c.Request.Context(), auditseal.ArchiveFilter{HostID: c.Query("hostId"), From: parseTime(c.Query("from")), To: parseTime(c.Query("to"))})
	if err != nil {
		unavailable(c, "log archive")
		return
	}
	out := make([]archiveView, 0, len(list))
	for _, item := range list {
		name := item.HostID
		if h.HostName != nil {
			name = h.HostName(item.HostID)
		}
		out = append(out, archiveView{Archived: item, Host: name})
	}
	failures, lastError := h.Archive.Failures(c.Request.Context())
	c.JSON(http.StatusOK, gin.H{"success": true, "archives": out, "failures": failures, "lastError": lastError})
}

// ArchiveImport brings an archived segment back for searching.
func (h *AuditKeepHandler) ArchiveImport(c *gin.Context) {
	who, ok := h.archiveReady(c, false)
	if !ok {
		return
	}
	item, err := h.Archive.Import(c.Request.Context(), c.Param("segmentId"))
	switch {
	case errors.Is(err, auditseal.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "archived segment not found"})
		return
	case errors.Is(err, auditseal.ErrArchiveDamaged):
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "archive_damaged", "message": err.Error()})
		return
	case err != nil:
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
		return
	}
	h.record(c, who, "audit.archive.import", item.SegmentID, item.HostID+" "+item.Source)
	c.JSON(http.StatusOK, gin.H{"success": true, "archive": item})
}
