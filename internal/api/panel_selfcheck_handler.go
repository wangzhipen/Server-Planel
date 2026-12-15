package api

import (
	"bytes"
	"context"
	"net/http"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/diagnostics"
	"github.com/dapenginfo/server-panel-v4/internal/panellog"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// PanelSelfCheckHandler runs the panel's self-check on demand and hands out a
// redacted diagnostics bundle.
type PanelSelfCheckHandler struct {
	Check diagnostics.SelfCheck
	Logs  *panellog.Ring
	// Sections adds hosts, releases and recent failures to the bundle.
	Sections func(context.Context) map[string]any
	Audit    *audit.Service
	// Usage measures stored data and forecasts the data disk.
	Usage diagnostics.DataUsage
}

func RegisterPanelSelfCheckRoutes(group *gin.RouterGroup, handler *PanelSelfCheckHandler) {
	group.GET(generated.GinPath("settings.panel.selfcheck"), handler.SelfCheck)
	group.GET(generated.GinPath("settings.panel.diagnostics"), handler.Bundle)
	group.GET(generated.GinPath("settings.panel.datausage"), handler.DataUsage)
}

func (h *PanelSelfCheckHandler) admin(c *gin.Context) (server.Principal, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return server.Principal{}, false
	}
	if principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return server.Principal{}, false
	}
	return principal, true
}

func (h *PanelSelfCheckHandler) SelfCheck(c *gin.Context) {
	if _, ok := h.admin(c); !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "report": h.Check.Run(c.Request.Context())})
}

// Bundle answers ?mask=0 with addresses left in; anything else masks them.
func (h *PanelSelfCheckHandler) Bundle(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	mask := c.Query("mask") != "0"
	input := diagnostics.BundleInput{Report: h.Check.Run(c.Request.Context()), Logs: []string{}, MaskAddresses: mask, Now: time.Now()}
	if h.Logs != nil {
		for _, entry := range h.Logs.Entries(panellog.Filter{Limit: 5000}) {
			line := entry.Time.UTC().Format("2006-01-02T15:04:05.000Z") + " " + entry.Level + " " + entry.Message
			if entry.RequestID != "" {
				line += " [" + entry.RequestID + "]"
			}
			input.Logs = append(input.Logs, line)
		}
	}
	if h.Sections != nil {
		input.Sections = h.Sections(c.Request.Context())
	}
	var body bytes.Buffer
	if err := diagnostics.WriteBundle(&body, input); err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "cannot build the bundle: " + err.Error()})
		return
	}
	message := "addresses masked"
	if !mask {
		message = "addresses kept"
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "settings.panel_diagnostics.download", Target: "panel", Outcome: "success", Message: message})
	name := "panel-diagnostics-" + time.Now().UTC().Format("20060102T150405Z") + ".zip"
	c.Header("Content-Disposition", `attachment; filename="`+name+`"`)
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "application/zip", body.Bytes())
}

// DataUsage reports what the panel stores and when the data disk fills.
func (h *PanelSelfCheckHandler) DataUsage(c *gin.Context) {
	if _, ok := h.admin(c); !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "usage": h.Usage.Measure(c.Request.Context())})
}
