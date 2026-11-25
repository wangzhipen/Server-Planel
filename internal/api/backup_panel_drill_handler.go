package api

import (
	"errors"
	"io"
	"net/http"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	"github.com/gin-gonic/gin"
)

// Off-site panel restore drills: the newest copy of the panel's own bundle
// on each off-site target is fetched back and trial-restored, so the copy
// that survives the panel server is known to rebuild it. Administrators only.

func (h *BackupHandler) panelDrills(c *gin.Context) (*backupcenter.PanelDrills, bool) {
	if h.service == nil || h.service.PanelDrills == nil {
		writeBackupError(c, backupcenter.ErrUnavailable)
		return nil, false
	}
	return h.service.PanelDrills, true
}

func writePanelDrillError(c *gin.Context, err error) {
	if errors.Is(err, backupcenter.ErrPanelDrillBusy) {
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "PANEL_DRILL_BUSY", "message": "已有一次面板恢复演练在进行 / a panel restore drill is already running"})
		return
	}
	writeOffsiteError(c, err)
}

func (h *BackupHandler) PanelDrills(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !requireAdmin(c) {
		return
	}
	drills, ok := h.panelDrills(c)
	if !ok {
		return
	}
	report, err := drills.Report(c.Request.Context(), actor, 20)
	if err != nil {
		writePanelDrillError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": report.Settings, "targets": report.Targets, "drills": report.Drills, "running": report.Running})
}

func (h *BackupHandler) RunPanelDrill(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !requireAdmin(c) {
		return
	}
	drills, ok := h.panelDrills(c)
	if !ok {
		return
	}
	var input generated.V8BackupPanelDrillRunInput
	if c.Request.ContentLength != 0 {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8<<10)
		if err := c.ShouldBindJSON(&input); err != nil && !errors.Is(err, io.EOF) {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid drill request"})
			return
		}
	}
	started, err := drills.RunNow(c.Request.Context(), actor, input.TargetId)
	if err != nil {
		writePanelDrillError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "drills": started})
}

func (h *BackupHandler) SavePanelDrillSettings(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !requireAdmin(c) {
		return
	}
	drills, ok := h.panelDrills(c)
	if !ok {
		return
	}
	var input generated.V8BackupPanelDrillSettingsInput
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8<<10)
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid drill settings"})
		return
	}
	settings, err := drills.SaveSettings(c.Request.Context(), actor, input.IntervalDays)
	if err != nil {
		writePanelDrillError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": settings})
}
