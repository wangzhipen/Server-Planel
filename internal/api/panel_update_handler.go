package api

import (
	"errors"
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/updates"
	"github.com/gin-gonic/gin"
)

// Panel updates (Settings → System): the channel and update source, checking
// for a newer signed release and the one-click upgrade (delivery plan 2.2).

func (h *PanelBackupHandler) upgrader(c *gin.Context) (*updates.Upgrader, bool) {
	if h.Upgrades == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "panel updates are not available on this server"})
		return nil, false
	}
	return h.Upgrades, true
}

func (h *PanelBackupHandler) UpdateInfo(c *gin.Context) {
	if _, ok := h.admin(c); !ok {
		return
	}
	upgrader, ok := h.upgrader(c)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "update": upgrader.View(c.Request.Context())})
}

func (h *PanelBackupHandler) SaveUpdateConfig(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	upgrader, ok := h.upgrader(c)
	if !ok {
		return
	}
	var input updates.Config
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid update settings"})
		return
	}
	saved, err := upgrader.SaveConfig(c.Request.Context(), input)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "the channel must be stable or test and the source an http(s) address without a password or query"})
		return
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "settings.panel_update.config", Target: "panel", Outcome: "success", Message: saved.Channel + " " + saved.FeedURL})
	c.JSON(http.StatusOK, gin.H{"success": true, "update": upgrader.View(c.Request.Context())})
}

func (h *PanelBackupHandler) CheckUpdate(c *gin.Context) {
	if _, ok := h.admin(c); !ok {
		return
	}
	upgrader, ok := h.upgrader(c)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "update": upgrader.Check(c.Request.Context())})
}

// StartUpgrade downloads the newer release in the background; once it is
// verified the root unit installs it and the panel restarts on it.
func (h *PanelBackupHandler) StartUpgrade(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	upgrader, ok := h.upgrader(c)
	if !ok {
		return
	}
	var input struct {
		Confirm string `json:"confirm"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || input.Confirm != "upgrade" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "the upgrade must be confirmed"})
		return
	}
	ctx := c.Request.Context()
	err := upgrader.Start(ctx, principal.Username)
	status := http.StatusAccepted
	switch {
	case err == nil:
	case errors.Is(err, updates.ErrNotInstall), errors.Is(err, updates.ErrBusy), errors.Is(err, updates.ErrUpToDate):
		status = http.StatusConflict
	case errors.Is(err, updates.ErrNoFeed):
		status = http.StatusBadRequest
	default:
		status = http.StatusBadGateway
	}
	view := upgrader.View(ctx)
	outcome, message := "success", view.Current+" -> "
	if view.Download != nil {
		message += view.Download.Version
	}
	if err != nil {
		outcome, message = "failure", err.Error()
	}
	audit.RecordBestEffort(ctx, h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "settings.panel_update.upgrade", Target: "panel", Outcome: outcome, Message: message})
	if err != nil {
		c.JSON(status, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(status, gin.H{"success": true, "update": view})
}
