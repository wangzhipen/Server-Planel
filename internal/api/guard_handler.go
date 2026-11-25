package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/deletion"
	"github.com/dapenginfo/server-panel-v4/internal/guard"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/dapenginfo/server-panel-v4/internal/recovery"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// GuardHandler serves a host's guarded directories (log audit LA8).
type GuardHandler struct {
	Guard *guard.Service
	Hosts interface {
		AuthorizeLevel(user hosts.User, hostID string, need hosts.Level) (hosts.Host, error)
	}
	Audit audit.Recorder
	// Keep makes one of a directory's snapshots a recycle bin point.
	Keep func(ctx context.Context, user hosts.User, username, hostID, dir, stamp string) (recovery.Point, error)
}

func RegisterGuardRoutes(group *gin.RouterGroup, handler *GuardHandler) {
	group.GET(generated.GinPath("guard.settings"), handler.Settings)
	group.PUT(generated.GinPath("guard.update"), handler.Update)
	group.POST(generated.GinPath("guard.dirs.add"), handler.AddDir)
	group.POST(generated.GinPath("guard.dirs.remove"), handler.RemoveDir)
	group.POST(generated.GinPath("guard.snapshot"), handler.Snapshot)
	group.POST(generated.GinPath("guard.keep"), handler.KeepSnapshot)
}

// host authorizes the caller for the host at need and refuses Windows.
func (h *GuardHandler) host(c *gin.Context, need hosts.Level) (server.Principal, string, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return server.Principal{}, "", false
	}
	if h == nil || h.Guard == nil || h.Hosts == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "the directory guard is unavailable"})
		return server.Principal{}, "", false
	}
	hostID := strings.TrimSpace(c.Param("hostId"))
	host, err := h.Hosts.AuthorizeLevel(hosts.User{ID: principal.ID, Role: principal.Role}, hostID, need)
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
		return server.Principal{}, "", false
	}
	if !guard.Linux(host) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "guard_linux_only", "message": "the directory guard runs on Linux hosts"})
		return server.Principal{}, "", false
	}
	return principal, hostID, true
}

func (h *GuardHandler) record(c *gin.Context, principal server.Principal, hostID, action, target string, err error) {
	outcome, message := "success", ""
	if err != nil {
		outcome, message = "failed", err.Error()
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: action, HostID: hostID, Target: target, Outcome: outcome, Message: message})
}

func (h *GuardHandler) respond(c *gin.Context, hostID string, err error) {
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, guard.ErrInvalid) {
			status = http.StatusBadRequest
		}
		c.JSON(status, gin.H{"success": false, "message": err.Error()})
		return
	}
	settings, err := h.Guard.Settings(c.Request.Context(), hostID)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": settings})
}

func (h *GuardHandler) Settings(c *gin.Context) {
	if _, hostID, ok := h.host(c, hosts.LevelView); ok {
		h.respond(c, hostID, nil)
	}
}

// Update turns the guard and the auditd watches on or off; auditd changes
// the host's audit rules, so it needs manage access.
func (h *GuardHandler) Update(c *gin.Context) {
	principal, hostID, ok := h.host(c, hosts.LevelManage)
	if !ok {
		return
	}
	var input generated.V8GuardUpdateInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid guard settings"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Minute)
	defer cancel()
	host, err := h.Guard.SetHost(ctx, hostID, input.Enabled, input.Auditd)
	target := "guard " + map[bool]string{true: "on", false: "off"}[input.Enabled] + ", auditd " + map[bool]string{true: "on", false: "off"}[input.Auditd]
	if err == nil && host.AuditdError != "" && input.Auditd {
		target += " (" + host.AuditdError + ")"
	}
	h.record(c, principal, hostID, "guard.update", target, err)
	h.respond(c, hostID, err)
}

func (h *GuardHandler) AddDir(c *gin.Context) {
	principal, hostID, ok := h.host(c, hosts.LevelManage)
	if !ok {
		return
	}
	var input generated.V8GuardDirInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid directory"})
		return
	}
	_, err := h.Guard.AddDir(c.Request.Context(), hostID, input.Path, input.TextOnly)
	h.record(c, principal, hostID, "guard.dir_add", input.Path, err)
	h.respond(c, hostID, err)
}

func (h *GuardHandler) RemoveDir(c *gin.Context) {
	principal, hostID, ok := h.host(c, hosts.LevelManage)
	if !ok {
		return
	}
	var input generated.V8GuardDirInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid directory"})
		return
	}
	err := h.Guard.RemoveDir(c.Request.Context(), hostID, strings.TrimSpace(input.Path))
	h.record(c, principal, hostID, "guard.dir_remove", input.Path, err)
	h.respond(c, hostID, err)
}

// Snapshot takes a snapshot of one directory now.
func (h *GuardHandler) Snapshot(c *gin.Context) {
	principal, hostID, ok := h.host(c, hosts.LevelOperate)
	if !ok {
		return
	}
	var input generated.V8GuardDirInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid directory"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 50*time.Minute)
	defer cancel()
	err := h.Guard.Snapshot(ctx, hostID, strings.TrimSpace(input.Path))
	h.record(c, principal, hostID, "guard.snapshot", input.Path, err)
	h.respond(c, hostID, err)
}

// KeepSnapshot puts a snapshot in the recycle bin so it can be previewed
// and restored.
func (h *GuardHandler) KeepSnapshot(c *gin.Context) {
	principal, hostID, ok := h.host(c, hosts.LevelOperate)
	if !ok {
		return
	}
	var input generated.V8GuardKeepInput
	if err := c.ShouldBindJSON(&input); err != nil || h.Keep == nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid snapshot"})
		return
	}
	point, err := h.Keep(c.Request.Context(), hosts.User{ID: principal.ID, Role: principal.Role}, principal.Username, hostID, strings.TrimSpace(input.Path), strings.TrimSpace(input.Stamp))
	if err != nil {
		writeRecoveryError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "point": point})
}

// DeletionHandler serves the deletion card (LA8).
type DeletionHandler struct {
	// Card builds the card for the caller, refusing hosts they cannot see.
	Card func(ctx context.Context, user hosts.User, request deletion.Request) (deletion.Card, error)
	// Keep turns a card's candidate (a guard snapshot, a K8s export) into a
	// recycle bin point.
	Keep func(ctx context.Context, user hosts.User, username string, request deletion.Request, candidateID string) (recovery.Point, error)
}

func RegisterDeletionRoutes(group *gin.RouterGroup, handler *DeletionHandler) {
	group.GET(generated.GinPath("deletion.card"), handler.Get)
	group.POST(generated.GinPath("deletion.keep"), handler.KeepPoint)
}

func deletionRequest(eventID, hostID, target, at, actor, action string) deletion.Request {
	request := deletion.Request{EventID: strings.TrimSpace(eventID), HostID: strings.TrimSpace(hostID), Target: strings.TrimSpace(target), Actor: strings.TrimSpace(actor), Action: strings.TrimSpace(action)}
	request.At, _ = time.Parse(time.RFC3339, strings.TrimSpace(at))
	return request
}

func writeDeletionError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, deletion.ErrNotFound), errors.Is(err, hosts.ErrDenied), errors.Is(err, recovery.ErrDenied):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "the delete was not found"})
	case errors.Is(err, k8s.ErrNotFound), errors.Is(err, k8s.ErrExportNotFound), errors.Is(err, hosts.ErrHostNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, deletion.ErrInvalid), errors.Is(err, recovery.ErrInvalid), errors.Is(err, guard.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, k8s.ErrDenied):
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": err.Error()})
	default:
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
	}
}

// Get is ?eventId= (a host event) or ?hostId=&target=&at=&actor=&action=
// (a delete made in the panel).
func (h *DeletionHandler) Get(c *gin.Context) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return
	}
	if h == nil || h.Card == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "the deletion card is unavailable"})
		return
	}
	request := deletionRequest(c.Query("eventId"), c.Query("hostId"), c.Query("target"), c.Query("at"), c.Query("actor"), c.Query("action"))
	ctx, cancel := context.WithTimeout(c.Request.Context(), time.Minute)
	defer cancel()
	card, err := h.Card(ctx, hosts.User{ID: principal.ID, Role: principal.Role}, request)
	if err != nil {
		writeDeletionError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "card": card})
}

func (h *DeletionHandler) KeepPoint(c *gin.Context) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return
	}
	if h == nil || h.Keep == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "the deletion card is unavailable"})
		return
	}
	var input generated.V8DeletionKeepInput
	if err := c.ShouldBindJSON(&input); err != nil || strings.TrimSpace(input.CandidateId) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	request := deletionRequest(input.EventId, input.HostID, input.Target, input.At, "", "")
	point, err := h.Keep(c.Request.Context(), hosts.User{ID: principal.ID, Role: principal.Role}, principal.Username, request, strings.TrimSpace(input.CandidateId))
	if err != nil {
		writeDeletionError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "point": point})
}

// K8sExportHandler serves a cluster's hourly exports.
type K8sExportHandler struct {
	K8s *k8s.Service
	// Keep makes an export a recycle bin point of the whole namespace.
	Keep func(ctx context.Context, user hosts.User, username, exportID string) (recovery.Point, error)
}

func RegisterK8sExportRoutes(group *gin.RouterGroup, handler *K8sExportHandler) {
	group.GET(generated.GinPath("k8s.exports"), handler.List)
	group.POST(generated.GinPath("k8s.exports.set"), handler.Set)
	group.POST(generated.GinPath("k8s.exports.keep"), handler.KeepExport)
}

func (h *K8sExportHandler) respond(c *gin.Context, user hosts.User, clusterID string) {
	items, err := h.K8s.Exports(c.Request.Context(), user, clusterID, strings.TrimSpace(c.Query("namespace")))
	if err != nil {
		writeDeletionError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "enabled": h.K8s.ExportsEnabled(c.Request.Context(), clusterID), "exports": items})
}

func (h *K8sExportHandler) List(c *gin.Context) {
	user, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.K8s == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "kubernetes is unavailable"})
		return
	}
	h.respond(c, user, c.Param("clusterId"))
}

func (h *K8sExportHandler) Set(c *gin.Context) {
	user, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.K8s == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "kubernetes is unavailable"})
		return
	}
	var input generated.V8K8sExportsInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request"})
		return
	}
	if err := h.K8s.SetExports(c.Request.Context(), user, c.Param("clusterId"), input.Enabled); err != nil {
		writeDeletionError(c, err)
		return
	}
	h.respond(c, user, c.Param("clusterId"))
}

// KeepExport puts an export in the recycle bin (the whole namespace).
func (h *K8sExportHandler) KeepExport(c *gin.Context) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return
	}
	if h == nil || h.Keep == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "kubernetes is unavailable"})
		return
	}
	point, err := h.Keep(c.Request.Context(), hosts.User{ID: principal.ID, Role: principal.Role}, principal.Username, c.Param("exportId"))
	if err != nil {
		writeDeletionError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "point": point})
}
