package api

import (
	"compress/gzip"
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"io"
	"net/http"
	"os"
	"strconv"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/dapenginfo/server-panel-v4/internal/termrec"
	"github.com/gin-gonic/gin"
)

// TermRecHandler lists, plays back and deletes terminal recordings and
// turns recording on or off (administrators).
type TermRecHandler struct {
	Store *termrec.Store
	// SetEnabled stores the on/off setting.
	SetEnabled func(c *gin.Context, enabled bool) error
	// SetDesktopEnabled stores the remote desktop on/off setting.
	SetDesktopEnabled func(c *gin.Context, enabled bool) error
	Audit             *audit.Service
}

func RegisterTermRecRoutes(group *gin.RouterGroup, handler *TermRecHandler) {
	group.GET(generated.GinPath("terminal.recordings"), handler.List)
	group.GET(generated.GinPath("terminal.recordings.search"), handler.Search)
	group.GET(generated.GinPath("terminal.recording.cast"), handler.Cast)
	group.DELETE(generated.GinPath("terminal.recording.delete"), handler.Delete)
	group.PUT(generated.GinPath("terminal.recording.settings"), handler.Settings)
	group.GET(generated.GinPath("desktop.recordings"), handler.DesktopList)
	group.GET(generated.GinPath("desktop.recording.stream"), handler.DesktopStream)
	group.PUT(generated.GinPath("desktop.recording.settings"), handler.DesktopSettings)
	group.GET(generated.GinPath("desktop.recording.status"), handler.DesktopStatus)
}

// reader lets administrators and auditors look at recordings.
func (h *TermRecHandler) reader(c *gin.Context) (server.Principal, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if ok && principal.Role == hosts.RoleAuditor {
		if h == nil || h.Store == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "terminal recording is unavailable"})
			return server.Principal{}, false
		}
		return principal, true
	}
	return h.admin(c)
}

func (h *TermRecHandler) admin(c *gin.Context) (server.Principal, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return server.Principal{}, false
	}
	if principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return server.Principal{}, false
	}
	if h == nil || h.Store == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "terminal recording is unavailable"})
		return server.Principal{}, false
	}
	return principal, true
}

func (h *TermRecHandler) List(c *gin.Context) {
	if _, ok := h.reader(c); !ok {
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	enabled := h.Store.Enabled == nil || h.Store.Enabled()
	recordView(c, h.Audit, "terminal-recordings")
	c.JSON(http.StatusOK, gin.H{"success": true, "enabled": enabled, "recordings": h.Store.List(c.Query("hostId"), limit)})
}

// Search finds recorded output lines (usually echoed commands) containing q.
func (h *TermRecHandler) Search(c *gin.Context) {
	if _, ok := h.reader(c); !ok {
		return
	}
	query := c.Query("q")
	if len([]rune(query)) < 2 || len(query) > 200 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "search for 2 to 200 characters"})
		return
	}
	recordView(c, h.Audit, "terminal-recordings")
	c.JSON(http.StatusOK, gin.H{"success": true, "matches": h.Store.Search(c.Query("hostId"), query, 100)})
}

func (h *TermRecHandler) Cast(c *gin.Context) {
	principal, ok := h.reader(c)
	if !ok {
		return
	}
	meta, path, err := h.Store.Get(c.Param("recordingId"))
	if errors.Is(err, termrec.ErrNotFound) || meta.Kind != "" {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "recording not found"})
		return
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "terminal.recording.play", HostID: meta.HostID, Target: meta.ID, Outcome: "success"})
	c.Header("Content-Type", "application/x-asciicast")
	c.Header("Cache-Control", "no-store")
	c.File(path)
}

func (h *TermRecHandler) Delete(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	err := h.Store.Delete(c.Param("recordingId"))
	outcome := "success"
	if err != nil {
		outcome = "failed"
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "terminal.recording.delete", Target: c.Param("recordingId"), Outcome: outcome})
	if errors.Is(err, termrec.ErrHeld) {
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "legal_hold", "message": err.Error()})
		return
	}
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "recording not found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *TermRecHandler) Settings(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	var input struct {
		Enabled bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || h.SetEnabled == nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid setting"})
		return
	}
	err := h.SetEnabled(c, input.Enabled)
	outcome := "success"
	if err != nil {
		outcome = "failed"
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "terminal.recording.settings", Target: strconv.FormatBool(input.Enabled), Outcome: outcome})
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "enabled": input.Enabled})
}

// DesktopList lists remote desktop recordings and whether new sessions are recorded.
func (h *TermRecHandler) DesktopList(c *gin.Context) {
	if _, ok := h.reader(c); !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "enabled": h.Store.DesktopRecording(), "recordings": h.Store.ListDesktop(c.Query("hostId"), 200)})
}

// DesktopStream sends a desktop recording uncompressed, as the Guacamole
// player reads it.
func (h *TermRecHandler) DesktopStream(c *gin.Context) {
	principal, ok := h.reader(c)
	if !ok {
		return
	}
	meta, path, err := h.Store.Get(c.Param("recordingId"))
	if err != nil || meta.Kind != termrec.KindDesktop {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "recording not found"})
		return
	}
	file, err := os.Open(path)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "recording not found"})
		return
	}
	defer file.Close()
	reader, err := gzip.NewReader(file)
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "the recording is damaged"})
		return
	}
	defer reader.Close()
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "desktop.recording.play", HostID: meta.HostID, Target: meta.ID, Outcome: "success"})
	c.Header("Content-Type", "text/plain; charset=utf-8")
	c.Header("Cache-Control", "no-store")
	c.Status(http.StatusOK)
	// A recording cut off mid-write still plays up to where it stops.
	_, _ = io.Copy(c.Writer, reader)
}

// DesktopSettings turns remote desktop recording on or off.
func (h *TermRecHandler) DesktopSettings(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	var input struct {
		Enabled bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || h.SetDesktopEnabled == nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid setting"})
		return
	}
	err := h.SetDesktopEnabled(c, input.Enabled)
	outcome := "success"
	if err != nil {
		outcome = "failed"
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "desktop.recording.settings", Target: strconv.FormatBool(input.Enabled), Outcome: outcome})
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "enabled": input.Enabled})
}

// DesktopStatus tells anyone opening a remote desktop whether it is recorded.
func (h *TermRecHandler) DesktopStatus(c *gin.Context) {
	if _, ok := server.CurrentPrincipal(c); !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return
	}
	recording := h != nil && h.Store != nil && h.Store.DesktopRecording()
	c.JSON(http.StatusOK, gin.H{"success": true, "enabled": recording})
}
