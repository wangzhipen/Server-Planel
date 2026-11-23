package api

import (
	"errors"
	"net/http"
	"strings"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	pluginregistry "github.com/dapenginfo/server-panel-v4/internal/plugin"
	pluginservice "github.com/dapenginfo/server-panel-v4/internal/service/plugin"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
	"github.com/gin-gonic/gin"
)

type PluginHandler struct {
	service *pluginservice.Service
	trust   *pluginTrust
}

func NewPluginHandler(service *pluginservice.Service) *PluginHandler {
	return &PluginHandler{service: service}
}

// WithTrust turns on plugin source signing, kept in settings.
func (h *PluginHandler) WithTrust(store *settings.Service, recorder audit.Recorder) *PluginHandler {
	h.trust = &pluginTrust{settings: store, audit: recorder}
	return h
}

func RegisterPluginRoutes(group *gin.RouterGroup, handler *PluginHandler) {
	group.GET(generated.GinPath("plugins.list"), handler.List)
	group.GET(generated.GinPath("plugins.detail"), handler.Detail)
	group.GET(generated.GinPath("plugins.contract"), handler.Contract)
	group.POST(generated.GinPath("plugins.install"), handler.Install)
	group.POST(generated.GinPath("plugins.preview"), handler.Preview)
	group.PATCH(generated.GinPath("plugins.state"), handler.State)
	group.DELETE(generated.GinPath("plugins.uninstall"), handler.Uninstall)
	group.GET(generated.GinPath("plugins.trust"), handler.Trust)
	group.PUT(generated.GinPath("plugins.trustUpdate"), handler.UpdateTrust)
}

func (h *PluginHandler) List(c *gin.Context) {
	items, err := h.service.List(c.Request.Context())
	if err != nil {
		writePluginServiceError(c, err)
		return
	}
	signers := h.trust.signers(c.Request.Context())
	result := make([]gin.H, 0, len(items))
	for _, item := range items {
		result = append(result, withSigner(mapPlugin(item), item, signers))
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "plugins": result})
}

func (h *PluginHandler) Detail(c *gin.Context) {
	item, err := h.service.Get(c.Request.Context(), c.Param("pluginId"))
	if err != nil {
		writePluginServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "plugin": withSigner(mapPlugin(item), item, h.trust.signers(c.Request.Context()))})
}

func (h *PluginHandler) Contract(c *gin.Context) {
	value, err := h.service.Contract(c.Request.Context(), c.Param("pluginId"))
	if err != nil {
		writePluginServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "plugin": mapPlugin(value.Plugin), "frontendRoute": value.FrontendRoute, "frontendEntry": value.FrontendEntry, "backendEnabled": value.BackendEnabled, "tools": mapTools(value.Tools)})
}

func (h *PluginHandler) Install(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	input, manifest, check, ok := h.readPackage(c, true)
	if !ok {
		return
	}
	if input.Replace {
		item, held, err := h.service.Replace(c.Request.Context(), actor, manifest)
		if err != nil {
			writePluginServiceError(c, err)
			return
		}
		h.trust.recordSigner(c.Request.Context(), item.ID, item.Version, check)
		c.JSON(http.StatusOK, gin.H{"success": true, "plugin": withSigner(mapPlugin(item), item, h.trust.signers(c.Request.Context())), "held": held, "signature": check})
		return
	}
	item, err := h.service.Install(c.Request.Context(), actor, manifest)
	if err != nil {
		writePluginServiceError(c, err)
		return
	}
	h.trust.recordSigner(c.Request.Context(), item.ID, item.Version, check)
	c.JSON(http.StatusCreated, gin.H{"success": true, "plugin": withSigner(mapPlugin(item), item, h.trust.signers(c.Request.Context())), "signature": check})
}

// Preview says what installing a manifest would do: a new plugin, or an
// update with the version change and the permissions and tools it adds.
func (h *PluginHandler) Preview(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	_, manifest, check, ok := h.readPackage(c, false)
	if !ok {
		return
	}
	preview, err := h.service.Preview(c.Request.Context(), actor, manifest)
	if err != nil {
		writePluginServiceError(c, err)
		return
	}
	result := gin.H{"success": true, "plugin": mapPlugin(preview.Plugin), "change": preview.Change, "addedPermissions": preview.AddedPermissions, "removedPermissions": preview.RemovedPermissions, "addedTools": preview.AddedTools, "removedTools": preview.RemovedTools, "signature": check}
	if preview.Existing != nil {
		result["existing"] = mapPlugin(*preview.Existing)
	}
	c.JSON(http.StatusOK, result)
}

func (h *PluginHandler) State(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input generated.V8PluginStateRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid plugin state request"})
		return
	}
	item, err := h.service.SetEnabled(c.Request.Context(), actor, c.Param("pluginId"), input.Enabled)
	if err != nil {
		writePluginServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "plugin": mapPlugin(item)})
}

func (h *PluginHandler) Uninstall(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	pluginID := c.Param("pluginId")
	if err := h.service.Uninstall(c.Request.Context(), actor, pluginID); err != nil {
		writePluginServiceError(c, err)
		return
	}
	if h.trust != nil {
		_, _ = h.trust.update(c.Request.Context(), func(policy *pluginregistry.TrustPolicy) error {
			delete(policy.Signers, pluginID)
			return nil
		})
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func mapPlugin(item pluginregistry.Plugin) gin.H {
	status := item.Status
	if status == "" {
		status = "installed"
		if item.Enabled {
			status = "enabled"
		}
	}
	return gin.H{"id": item.ID, "name": item.Name, "version": item.Version, "description": item.Description, "type": item.Type, "frontend": item.Frontend, "backend": item.Backend, "permissions": item.Permissions, "tools": mapTools(item.MCPTools), "status": status, "enabled": item.Enabled, "installed": item.Installed, "builtIn": item.BuiltIn, "updatedAt": item.UpdatedAt.UTC().Format("2006-01-02T15:04:05.999999999Z07:00")}
}

func mapTools(items []pluginregistry.ToolManifest) []gin.H {
	result := make([]gin.H, 0, len(items))
	for _, item := range items {
		result = append(result, gin.H{"name": item.Name, "description": item.Description, "permission": item.Permission, "readOnly": item.ReadOnly, "inputSchema": item.InputSchema})
	}
	return result
}

func writePluginServiceError(c *gin.Context, err error) {
	status := http.StatusBadRequest
	message := "plugin runtime unavailable"
	switch {
	case errors.Is(err, pluginservice.ErrPermissionDenied):
		status, message = http.StatusForbidden, "admin access required"
	case errors.Is(err, pluginregistry.ErrMissing):
		status, message = http.StatusNotFound, "plugin not found"
	case errors.Is(err, pluginregistry.ErrProtected):
		status, message = http.StatusConflict, "built-in plugin cannot be disabled"
	case errors.Is(err, pluginservice.ErrBuiltIn):
		status, message = http.StatusConflict, "built-in plugins cannot be replaced"
	case errors.Is(err, pluginregistry.ErrExists):
		status, message = http.StatusConflict, "plugin already installed"
	case errors.Is(err, pluginregistry.ErrInvalid):
		status, message = http.StatusBadRequest, "plugin manifest is invalid"
	case errors.Is(err, pluginregistry.ErrRequired):
		status, message = http.StatusConflict, "plugin has dependents"
	case errors.Is(err, pluginservice.ErrUnavailable):
		status, message = http.StatusServiceUnavailable, "plugin runtime unavailable"
	case strings.Contains(strings.ToLower(err.Error()), "unavailable"):
		status, message = http.StatusServiceUnavailable, "plugin runtime unavailable"
	}
	c.JSON(status, gin.H{"success": false, "message": message})
}
