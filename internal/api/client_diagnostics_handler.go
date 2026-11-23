package api

import (
	"errors"
	"io"
	"net/http"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/clientdiag"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// ClientDiagnosticsHandler takes diagnostics from the Windows client (plan
// C10): any signed-in user uploads their own; administrators list, download
// and delete them. Every step is audited.
type ClientDiagnosticsHandler struct {
	Store *clientdiag.Store
	Audit *audit.Service
}

func RegisterClientDiagnosticsRoutes(group *gin.RouterGroup, handler *ClientDiagnosticsHandler) {
	group.POST(generated.GinPath("desktop.diagnostics.upload"), handler.Upload)
	group.GET(generated.GinPath("desktop.diagnostics.list"), handler.List)
	group.GET(generated.GinPath("desktop.diagnostics.file"), handler.File)
	group.DELETE(generated.GinPath("desktop.diagnostics.delete"), handler.Delete)
}

func (h *ClientDiagnosticsHandler) record(c *gin.Context, p server.Principal, action, target, outcome, message string) {
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: p.ID, Username: p.Username, Role: p.Role, Action: action, Target: target, Outcome: outcome, Message: message})
}

func clientDiagnosticsError(c *gin.Context, err error) {
	attachCause(c, err)
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, clientdiag.ErrTooLarge):
		status = http.StatusRequestEntityTooLarge
	case errors.Is(err, clientdiag.ErrNotZip):
		status = http.StatusBadRequest
	case errors.Is(err, clientdiag.ErrFull):
		status = http.StatusInsufficientStorage
	case errors.Is(err, clientdiag.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, clientdiag.ErrNoStorage):
		status = http.StatusServiceUnavailable
	}
	message := err.Error()
	if status == http.StatusInternalServerError {
		message = "the diagnostics could not be stored"
	}
	c.JSON(status, gin.H{"success": false, "message": message})
}

func (h *ClientDiagnosticsHandler) Upload(c *gin.Context) {
	p, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return
	}
	if h == nil || h.Store == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "diagnostics store unavailable"})
		return
	}
	body := http.MaxBytesReader(c.Writer, c.Request.Body, clientdiag.MaxFile+1)
	entry, err := h.Store.Save(p.ID, p.Username, c.Query("note"), c.GetHeader("X-Client-Version"), body)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			err = clientdiag.ErrTooLarge
		}
		h.record(c, p, "desktop.diagnostics.upload", "", "failure", err.Error())
		clientDiagnosticsError(c, err)
		return
	}
	h.record(c, p, "desktop.diagnostics.upload", entry.ID, "success", "client diagnostics uploaded")
	c.JSON(http.StatusOK, gin.H{"success": true, "diagnostics": entry})
}

func (h *ClientDiagnosticsHandler) List(c *gin.Context) {
	p, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return
	}
	if p.Role != "admin" {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return
	}
	if h == nil || h.Store == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "diagnostics store unavailable"})
		return
	}
	entries, err := h.Store.List()
	if err != nil {
		clientDiagnosticsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "diagnostics": entries, "retentionDays": int(clientdiag.Retention.Hours() / 24), "maxMB": clientdiag.MaxFile >> 20})
}

func (h *ClientDiagnosticsHandler) File(c *gin.Context) {
	p, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return
	}
	if p.Role != "admin" {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return
	}
	if h == nil || h.Store == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "diagnostics store unavailable"})
		return
	}
	entry, file, err := h.Store.Open(c.Param("diagnosticsId"))
	if err != nil {
		clientDiagnosticsError(c, err)
		return
	}
	defer file.Close()
	h.record(c, p, "desktop.diagnostics.download", entry.ID, "success", "client diagnostics of "+entry.Username+" downloaded")
	shortID := entry.ID
	if len(shortID) > 6 {
		shortID = shortID[:6]
	}
	c.Header("Content-Type", "application/zip")
	c.Header("Content-Disposition", `attachment; filename="ServerPanel-diagnostics-`+entry.CreatedAt.Format("20060102-150405")+"-"+shortID+`.zip"`)
	c.Header("Cache-Control", "no-store")
	c.Status(http.StatusOK)
	_, _ = io.Copy(c.Writer, file)
}

func (h *ClientDiagnosticsHandler) Delete(c *gin.Context) {
	p, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return
	}
	if p.Role != "admin" {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return
	}
	if h == nil || h.Store == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "diagnostics store unavailable"})
		return
	}
	entry, err := h.Store.Delete(c.Param("diagnosticsId"))
	if err != nil {
		clientDiagnosticsError(c, err)
		return
	}
	h.record(c, p, "desktop.diagnostics.delete", entry.ID, "success", "client diagnostics of "+entry.Username+" deleted")
	c.JSON(http.StatusOK, gin.H{"success": true})
}
