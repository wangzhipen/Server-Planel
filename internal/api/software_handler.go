package api

import (
	"errors"
	"net/http"
	"strings"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/logctx"
	"github.com/dapenginfo/server-panel-v4/internal/software"
	"github.com/gin-gonic/gin"
)

type SoftwareHandler struct{ service *software.Service }

func NewSoftwareHandler(service *software.Service) *SoftwareHandler {
	return &SoftwareHandler{service: service}
}

func RegisterSoftwareRoutes(group *gin.RouterGroup, handler *SoftwareHandler) {
	group.GET(generated.GinPath("software.catalog"), handler.Catalog)
	group.GET(generated.GinPath("software.compatibility"), handler.Compatibility)
	group.GET(generated.GinPath("software.installed"), handler.Installed)
	group.POST(generated.GinPath("software.preflight"), handler.Preflight)
	group.GET(generated.GinPath("software.tasks"), handler.List)
	group.POST(generated.GinPath("software.task.create"), handler.Create)
	group.GET(generated.GinPath("software.task.detail"), handler.Detail)
	group.POST(generated.GinPath("software.task.start"), handler.Start)
	group.POST(generated.GinPath("software.task.cancel"), handler.Cancel)
	group.GET(generated.GinPath("software.task.logs"), handler.Logs)
	group.GET(generated.GinPath("software.task.events"), handler.Events)
}

func (h *SoftwareHandler) Compatibility(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || h.service == nil {
		return
	}
	hostID := strings.TrimSpace(c.Query("hostId"))
	softwareID := strings.TrimSpace(c.Query("softwareId"))
	if hostID == "" || softwareID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "hostId and softwareId required"})
		return
	}
	result, err := h.service.Compatibility(c.Request.Context(), actor, hostID, softwareID, c.Query("version"))
	if err != nil {
		h.error(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "compatibility": result, "status": result.Status, "checks": result.Checks, "remediations": result.Remediations})
}

func (h *SoftwareHandler) Catalog(c *gin.Context) {
	if h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "software unavailable"})
		return
	}
	result := h.service.SearchCatalog(software.CatalogFilter{
		Query: c.Query("q"), Category: c.Query("category"), Tag: c.Query("tag"),
		Platform: c.Query("platform"), Architecture: c.Query("architecture"),
		Availability: c.Query("availability"),
		Page:         queryIntValue(c.Query("page"), 1), PageSize: queryIntValue(c.Query("pageSize"), 24),
	})
	// The catalog response carries executable software and declarative
	// blueprints together. Catalog-only entries remain visible for planning,
	// while the service refuses to execute them until artifacts and a verified
	// acceptance path exist.
	c.JSON(http.StatusOK, gin.H{"success": true, "software": result.Items, "blueprints": h.service.Blueprints(), "total": result.Total, "page": result.Page, "pageSize": result.PageSize})
}

func (h *SoftwareHandler) Installed(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || h.service == nil {
		return
	}
	hostID := strings.TrimSpace(c.Query("hostId"))
	if hostID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "hostId required"})
		return
	}
	items, err := h.service.Installed(c.Request.Context(), actor, hostID)
	if err != nil {
		h.error(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "installed": items})
}

func (h *SoftwareHandler) Preflight(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || h.service == nil {
		return
	}
	var input generated.V8SoftwarePreflightRequest
	if err := c.ShouldBindJSON(&input); err != nil || strings.TrimSpace(input.HostID) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid software preflight request"})
		return
	}
	result, err := h.service.Preflight(c.Request.Context(), actor, input.HostID, input.TargetDir, input.SoftwareId, input.Version)
	if err != nil {
		h.error(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "preflight": result, "status": result.Status, "errorCode": result.ErrorCode})
}

func (h *SoftwareHandler) List(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || h.service == nil {
		return
	}
	filter := software.Filter{HostID: strings.TrimSpace(c.Query("hostId")), Status: software.Status(strings.TrimSpace(c.Query("status"))), Limit: queryIntValue(c.Query("limit"), 50), Offset: queryIntValue(c.Query("offset"), 0)}
	items, total, err := h.service.List(c.Request.Context(), actor, filter)
	if err != nil {
		h.error(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "tasks": items, "total": total})
}

func (h *SoftwareHandler) Create(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || h.service == nil {
		return
	}
	var input generated.V8SoftwareTaskInput
	if err := c.ShouldBindJSON(&input); err != nil || strings.TrimSpace(input.HostID) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid software task request"})
		return
	}
	task, err := h.service.Create(c.Request.Context(), actor, input.HostID, input.Operation, input.SoftwareId, input.Version, input.TargetDir)
	if err != nil {
		h.error(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "task": task})
}

func (h *SoftwareHandler) Detail(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || h.service == nil {
		return
	}
	task, err := h.service.Get(c.Request.Context(), actor, c.Param("taskId"))
	if err != nil {
		h.error(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "task": task})
}
func (h *SoftwareHandler) Start(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || h.service == nil {
		return
	}
	id := c.Param("taskId")
	if err := h.service.Start(c.Request.Context(), actor, id); err != nil {
		h.error(c, err)
		return
	}
	task, err := h.service.Get(c.Request.Context(), actor, id)
	if err != nil {
		h.error(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "task": task})
}
func (h *SoftwareHandler) Cancel(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || h.service == nil {
		return
	}
	task, _, err := h.service.Cancel(c.Request.Context(), actor, c.Param("taskId"))
	if err != nil {
		h.error(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "task": task})
}
func (h *SoftwareHandler) Logs(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || h.service == nil {
		return
	}
	task, logs, err := h.service.Logs(c.Request.Context(), actor, c.Param("taskId"), queryIntValue(c.Query("after"), 0), queryIntValue(c.Query("limit"), 200))
	if err != nil {
		h.error(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "task": task, "logs": logs})
}
func (h *SoftwareHandler) Events(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || h.service == nil {
		return
	}
	task, events, err := h.service.Events(c.Request.Context(), actor, c.Param("taskId"))
	if err != nil {
		h.error(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "task": task, "events": events})
}

func (h *SoftwareHandler) error(c *gin.Context, err error) {
	attachCause(c, err)
	if requestGone(c) {
		return
	}
	status, message := http.StatusInternalServerError, "software service unavailable"
	switch {
	case errors.Is(err, hosts.ErrDenied):
		status, message = http.StatusForbidden, "host access denied"
	case errors.Is(err, software.ErrTaskNotFound):
		status, message = http.StatusNotFound, "software task not found"
	case errors.Is(err, software.ErrUnsupportedSoftware), errors.Is(err, software.ErrInvalidVersion), errors.Is(err, software.ErrInvalidTargetDir), errors.Is(err, software.ErrUnsupportedTarget), errors.Is(err, software.ErrInvalidTask), errors.Is(err, software.ErrDependencyMissing), errors.Is(err, software.ErrDependencyConflict), errors.Is(err, software.ErrDependencyCycle), errors.Is(err, software.ErrArtifactSourceForbidden):
		status, message = http.StatusBadRequest, "software request is invalid"
	case errors.Is(err, software.ErrArtifactChecksumMismatch), errors.Is(err, software.ErrDependencyIncompatible), errors.Is(err, software.ErrArtifactDownloadFailed):
		status, message = http.StatusUnprocessableEntity, "software artifact or dependency verification failed"
	case errors.Is(err, software.ErrInvalidTransition):
		status, message = http.StatusConflict, "software task state does not allow this operation"
	case errors.Is(err, software.ErrUnavailable):
		status, message = http.StatusServiceUnavailable, "software deployment unavailable"
	case agentOffline(err):
		status, message = http.StatusServiceUnavailable, agentOfflineMessage
	default:
		logctx.Error(logctx.With(c.Request.Context(), logctx.Fields{Host: nonEmptyParam(c.Param("hostId"), c.Query("hostId"))}), "software request failed", "error", err)
	}
	c.JSON(status, gin.H{"success": false, "message": message})
}
