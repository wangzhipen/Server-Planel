package api

import (
	"errors"
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/panelmigrate"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// PanelMigrationHandler drives the panel migration wizard: start (mark the
// database and back it up), check the new panel, hand the Agents over,
// follow them and cancel.
type PanelMigrationHandler struct {
	Service *panelmigrate.Service
	Audit   *audit.Service
}

func RegisterPanelMigrationRoutes(group *gin.RouterGroup, handler *PanelMigrationHandler) {
	group.GET(generated.GinPath("settings.panel.migration"), handler.Get)
	group.POST(generated.GinPath("settings.panel.migration.start"), handler.Start)
	group.POST(generated.GinPath("settings.panel.migration.check"), handler.Check)
	group.POST(generated.GinPath("settings.panel.migration.handover"), handler.Handover)
	group.POST(generated.GinPath("settings.panel.migration.refresh"), handler.Refresh)
	group.DELETE(generated.GinPath("settings.panel.migration.cancel"), handler.Cancel)
}

func (h *PanelMigrationHandler) admin(c *gin.Context) (server.Principal, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return server.Principal{}, false
	}
	if principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return server.Principal{}, false
	}
	if h.Service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "panel migration is unavailable"})
		return server.Principal{}, false
	}
	return principal, true
}

func (h *PanelMigrationHandler) fail(c *gin.Context, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, panelmigrate.ErrInvalid):
		status = http.StatusBadRequest
	case errors.Is(err, panelmigrate.ErrNone):
		status = http.StatusNotFound
	case errors.Is(err, panelmigrate.ErrBusy):
		status = http.StatusConflict
	}
	c.JSON(status, gin.H{"success": false, "message": err.Error()})
}

func (h *PanelMigrationHandler) record(c *gin.Context, principal server.Principal, action, target string, err error) {
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: action, Target: target, Outcome: outcome})
}

func (h *PanelMigrationHandler) Get(c *gin.Context) {
	if _, ok := h.admin(c); !ok {
		return
	}
	view, err := h.Service.Get(c.Request.Context())
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "migration": view})
}

func (h *PanelMigrationHandler) Start(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	var input struct {
		NewURL string `json:"newUrl"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	view, err := h.Service.Start(c.Request.Context(), input.NewURL, principal.Username)
	if errors.Is(err, panelmigrate.ErrNoBackup) {
		// The migration is recorded; the backup has to be made by hand.
		h.record(c, principal, "settings.panel_migration.start", view.NewURL, nil)
		c.JSON(http.StatusOK, gin.H{"success": true, "migration": view, "warning": "本机还没有面板备份服务，无法自动生成备份；请升级后重试，或在本机执行 panel-backup.sh。"})
		return
	}
	h.record(c, principal, "settings.panel_migration.start", input.NewURL, err)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "migration": view})
}

func (h *PanelMigrationHandler) Check(c *gin.Context) {
	if _, ok := h.admin(c); !ok {
		return
	}
	check, err := h.Service.CheckNew(c.Request.Context())
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "reachable": check.Reachable, "ready": check.Ready, "proven": check.Proven, "version": check.Version, "message": check.Message})
}

func (h *PanelMigrationHandler) Handover(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	var input struct {
		Confirm bool `json:"confirm"`
	}
	if c.ShouldBindJSON(&input) != nil || !input.Confirm {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "the hand-over must be confirmed"})
		return
	}
	view, err := h.Service.Handover(c.Request.Context())
	h.record(c, principal, "settings.panel_migration.handover", view.NewURL, err)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "migration": view})
}

func (h *PanelMigrationHandler) Refresh(c *gin.Context) {
	if _, ok := h.admin(c); !ok {
		return
	}
	view, err := h.Service.Refresh(c.Request.Context())
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "migration": view})
}

func (h *PanelMigrationHandler) Cancel(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	before, _ := h.Service.Get(c.Request.Context())
	view, err := h.Service.Cancel(c.Request.Context())
	h.record(c, principal, "settings.panel_migration.cancel", before.NewURL, err)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "migration": view})
}
