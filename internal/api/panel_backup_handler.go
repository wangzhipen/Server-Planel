package api

import (
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/panelbackup"
	"github.com/dapenginfo/server-panel-v4/internal/panellog"
	"github.com/dapenginfo/server-panel-v4/internal/panelrelease"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/dapenginfo/server-panel-v4/internal/smoke"
	"github.com/dapenginfo/server-panel-v4/internal/updates"
	"github.com/gin-gonic/gin"
)

// PanelBackupHandler shows the panel's own disaster-recovery backups, asks
// the root backup unit for a new one, and hands a bundle out encrypted with
// a passphrase the administrator chooses (a bundle holds every key).
type PanelBackupHandler struct {
	Store panelbackup.Store
	// Copies: what the Windows clients keep of these backups.
	Copies *panelbackup.Copies
	// Smoke holds the latest post-upgrade check, shown beside the backups.
	Smoke *smoke.Runner
	Audit *audit.Service
	// Releases: the releases kept on this server and the one-click rollback.
	Releases panelrelease.Store
	// Logs: the panel's own recent log lines.
	Logs *panellog.Ring
	// Upgrades: newer signed releases and the one-click upgrade.
	Upgrades *updates.Upgrader
}

func RegisterPanelBackupRoutes(group *gin.RouterGroup, handler *PanelBackupHandler) {
	group.GET("/settings/panel-backups", handler.List)
	group.POST("/settings/panel-backups", handler.Run)
	group.POST("/settings/panel-backups/download", handler.Download)
	group.POST("/settings/panel-backups/copies", handler.ReportCopy)
	group.POST("/settings/panel-backups/copies/enroll", handler.EnrollCopy)
	group.POST("/settings/panel-backups/copies/download", handler.DownloadCopy)
	group.DELETE("/settings/panel-backups/copies/:id", handler.RemoveCopy)
	group.GET("/settings/upgrade-check", handler.UpgradeCheck)
	group.GET("/settings/panel-release", handler.ReleaseInfo)
	group.POST("/settings/panel-release/rollback", handler.Rollback)
	group.GET("/settings/panel-update", handler.UpdateInfo)
	group.PUT("/settings/panel-update", handler.SaveUpdateConfig)
	group.POST("/settings/panel-update/check", handler.CheckUpdate)
	group.POST("/settings/panel-update/upgrade", handler.StartUpgrade)
	group.GET(generated.GinPath("settings.panel.logs"), handler.PanelLogs)
}

// PanelLogs returns the panel's recent log lines: ?level=warn|error, ?q=
// words, ?after= sequence (follow), ?limit=.
func (h *PanelBackupHandler) PanelLogs(c *gin.Context) {
	if _, ok := h.admin(c); !ok {
		return
	}
	if h.Logs == nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "entries": []panellog.Entry{}})
		return
	}
	after, _ := strconv.ParseInt(c.Query("after"), 10, 64)
	limit, _ := strconv.Atoi(c.Query("limit"))
	c.JSON(http.StatusOK, gin.H{"success": true, "entries": h.Logs.Entries(panellog.Filter{Level: c.Query("level"), Query: c.Query("q"), After: after, Limit: limit})})
}

func (h *PanelBackupHandler) ReleaseInfo(c *gin.Context) {
	if _, ok := h.admin(c); !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "release": h.Releases.Info()})
}

// Rollback asks the root unit to put the previous release back. The panel
// restarts on it within a minute; the page waits for it to come back.
func (h *PanelBackupHandler) Rollback(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	var input struct {
		RestoreDB bool   `json:"restoreDb"`
		Confirm   string `json:"confirm"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || input.Confirm != "rollback" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "rollback must be confirmed"})
		return
	}
	info := h.Releases.Info()
	err := h.Releases.RequestRollback(input.RestoreDB, principal.Username, time.Now())
	switch {
	case errors.Is(err, panelrelease.ErrUnavailable):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "this server has no rollback unit yet; it is installed by the next upgrade"})
		return
	case errors.Is(err, panelrelease.ErrBusy):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "a rollback is already in progress"})
		return
	case errors.Is(err, panelrelease.ErrNoPrevious):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "no earlier release is kept on this server"})
		return
	case err != nil:
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "cannot request the rollback: " + err.Error()})
		return
	}
	message := info.Current + " -> " + info.Previous
	if input.RestoreDB {
		message += " (database restored)"
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "settings.panel_release.rollback", Target: "panel", Outcome: "success", Message: message})
	c.JSON(http.StatusAccepted, gin.H{"success": true, "pending": true})
}

func (h *PanelBackupHandler) admin(c *gin.Context) (server.Principal, bool) {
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

func (h *PanelBackupHandler) List(c *gin.Context) {
	if _, ok := h.admin(c); !ok {
		return
	}
	bundles, err := h.Store.List()
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "无法读取备份目录：" + err.Error()})
		return
	}
	answer := gin.H{"success": true, "scheduled": panelbackup.Scheduled(), "pending": h.Store.Pending(), "bundles": bundles}
	if last, ok := h.Store.Last(); ok {
		answer["last"] = last
	}
	if drill, ok := h.Store.Drill(); ok {
		answer["drill"] = drill
	}
	if files, err := h.Store.Files(); err == nil {
		answer["files"] = files
	}
	if status, ok := h.Store.FilesStatus(); ok {
		answer["filesLast"] = status
	}
	copies := []gin.H{}
	if list, err := h.Copies.List(c.Request.Context()); err == nil {
		for _, item := range list {
			entry := gin.H{"id": item.ID, "computer": item.Computer, "user": item.User, "name": item.Name, "size": item.Size, "kept": item.Kept, "since": item.Since, "seenAt": item.SeenAt, "problem": item.Problem, "drill": item.Drill, "stale": item.Stale(time.Now())}
			if !item.At.IsZero() {
				entry["at"] = item.At
			}
			copies = append(copies, entry)
		}
	}
	answer["copies"] = copies
	c.JSON(http.StatusOK, answer)
}

// ReportCopy is a client saying what it keeps on its computer.
func (h *PanelBackupHandler) ReportCopy(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	var input panelbackup.ComputerCopy
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	input.User = principal.Username
	bundles, _ := h.Store.List()
	_, err := h.Copies.Report(c.Request.Context(), input, func(name string) string {
		for _, bundle := range bundles {
			if bundle.Name == name {
				return bundle.SHA256
			}
		}
		return ""
	})
	if err != nil {
		writeCopyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func writeCopyError(c *gin.Context, err error) {
	status := http.StatusBadRequest
	if errors.Is(err, panelbackup.ErrNoCopy) {
		status = http.StatusNotFound
	}
	attachCause(c, err)
	c.JSON(status, gin.H{"success": false, "message": err.Error()})
}

// EnrollCopy lets a computer fetch a backup every day. The gateway asks the
// administrator to confirm it is them (reauth), as for a download by hand.
func (h *PanelBackupHandler) EnrollCopy(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	var input panelbackup.ComputerCopy
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	input.User = principal.Username
	saved, err := h.Copies.Enroll(c.Request.Context(), input)
	if err != nil {
		writeCopyError(c, err)
		return
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "settings.panel_backup.copy_enable", Target: saved.Computer, Outcome: "success"})
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// RemoveCopy stops expecting copies from a computer.
func (h *PanelBackupHandler) RemoveCopy(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	removed, found, err := h.Copies.Remove(c.Request.Context(), c.Param("id"))
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	if found {
		audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "settings.panel_backup.copy_remove", Target: removed.Computer, Outcome: "success"})
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *PanelBackupHandler) Run(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	if !panelbackup.Scheduled() {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "本机还没有安装面板备份服务（升级到新版本时由 upgrade.sh 安装）。"})
		return
	}
	if err := h.Store.Request(); err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "无法发起备份：" + err.Error()})
		return
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "settings.panel_backup.run", Target: "panel", Outcome: "success"})
	c.JSON(http.StatusAccepted, gin.H{"success": true, "pending": true})
}

func (h *PanelBackupHandler) Download(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	var input struct {
		Name       string `json:"name"`
		Passphrase string `json:"passphrase"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	if len([]rune(input.Passphrase)) < 8 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": panelbackup.ErrWeak.Error()})
		return
	}
	path, err := h.Store.Path(input.Name)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
		return
	}
	file, err := os.Open(path)
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "无法读取备份：" + err.Error()})
		return
	}
	defer file.Close()
	h.send(c, principal, file, input.Name, input.Passphrase)
}

// DownloadCopy is the daily download of an enrolled computer: without asking
// again, and only encrypted with the recovery code that computer enrolled.
func (h *PanelBackupHandler) DownloadCopy(c *gin.Context) {
	principal, ok := h.admin(c)
	if !ok {
		return
	}
	var input struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Code string `json:"code"`
		// What the computer already has of it, and of which contents.
		SHA256 string `json:"sha256"`
		Header []byte `json:"header"`
		Chunks uint32 `json:"chunks"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	if err := h.Copies.Allows(c.Request.Context(), input.ID, input.Code); err != nil {
		writeCopyError(c, err)
		return
	}
	path, err := h.Store.Path(input.Name)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
		return
	}
	file, err := os.Open(path)
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "无法读取备份：" + err.Error()})
		return
	}
	defer file.Close()
	resume := panelbackup.Resume{Header: input.Header, Chunks: input.Chunks}
	if info, err := file.Stat(); err == nil && resume.Valid(info.Size()) && h.Store.Unchanged(input.Name, input.SHA256) {
		audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "settings.panel_backup.download", Target: input.Name, Outcome: "success", Message: "resumed"})
		c.Header("X-Panel-Backup-Resume", strconv.FormatUint(uint64(input.Chunks), 10))
		c.Header("Content-Type", "application/octet-stream")
		c.Header("Cache-Control", "no-store")
		c.Status(http.StatusOK)
		if err := panelbackup.EncryptRest(c.Writer, file, input.Code, resume); err != nil && !errors.Is(err, panelbackup.ErrWeak) {
			attachCause(c, err)
		}
		return
	}
	h.send(c, principal, file, input.Name, input.Code)
}

func (h *PanelBackupHandler) send(c *gin.Context, principal server.Principal, file *os.File, name, passphrase string) {
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "settings.panel_backup.download", Target: name, Outcome: "success"})
	c.Header("Content-Type", "application/octet-stream")
	c.Header("Content-Disposition", `attachment; filename="`+name+`.enc"`)
	c.Header("Cache-Control", "no-store")
	c.Status(http.StatusOK)
	if err := panelbackup.Encrypt(c.Writer, file, passphrase); err != nil && !errors.Is(err, panelbackup.ErrWeak) {
		attachCause(c, err)
	}
}

// UpgradeCheck returns the latest post-upgrade gate report.
func (h *PanelBackupHandler) UpgradeCheck(c *gin.Context) {
	if _, ok := h.admin(c); !ok {
		return
	}
	if h.Smoke != nil {
		if report, ok := h.Smoke.Last(); ok {
			c.JSON(http.StatusOK, gin.H{"success": true, "report": report})
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
