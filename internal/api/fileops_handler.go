package api

import (
	"errors"
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/fileops"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// FileOpsHandler serves the file manager's recycle bin, content search,
// permissions, archive jobs and edit history.
type FileOpsHandler struct {
	Files *fileops.Service
}

func RegisterFileOpsRoutes(group *gin.RouterGroup, handler *FileOpsHandler) {
	group.GET(generated.GinPath("files.trash"), handler.ListTrash)
	group.POST(generated.GinPath("files.trash.move"), handler.MoveToTrash)
	group.POST(generated.GinPath("files.trash.restore"), handler.Restore)
	group.DELETE(generated.GinPath("files.trash.purge"), handler.Purge)
	group.POST(generated.GinPath("files.grep"), handler.Grep)
	group.POST(generated.GinPath("files.permissions"), handler.Permissions)
	group.POST(generated.GinPath("files.archive"), handler.Archive)
	group.GET(generated.GinPath("files.versions"), handler.ListVersions)
	group.POST(generated.GinPath("files.version.save"), handler.SaveVersion)
	group.GET(generated.GinPath("files.version.detail"), handler.GetVersion)
}

func (h *FileOpsHandler) user(c *gin.Context) (hosts.User, string, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return hosts.User{}, "", false
	}
	if h == nil || h.Files == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "file operations are unavailable"})
		return hosts.User{}, "", false
	}
	return hosts.User{ID: principal.ID, Role: principal.Role}, principal.Username, true
}

func fileOpsError(c *gin.Context, err error) {
	status := http.StatusBadGateway
	switch {
	case errors.Is(err, hosts.ErrDenied):
		status = http.StatusForbidden
	case errors.Is(err, hosts.ErrHostNotFound), errors.Is(err, fileops.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, fileops.ErrInvalid), errors.Is(err, fileops.ErrUnsupported):
		status = http.StatusBadRequest
	}
	c.JSON(status, gin.H{"success": false, "message": err.Error()})
}

func (h *FileOpsHandler) ListTrash(c *gin.Context) {
	user, _, ok := h.user(c)
	if !ok {
		return
	}
	items, err := h.Files.ListTrash(c.Request.Context(), user, c.Param("hostId"))
	if err != nil {
		fileOpsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "items": items, "retentionDays": int(fileops.TrashRetention.Hours() / 24)})
}

func (h *FileOpsHandler) MoveToTrash(c *gin.Context) {
	user, username, ok := h.user(c)
	if !ok {
		return
	}
	var input struct {
		Paths []string `json:"paths"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "pick the paths to delete"})
		return
	}
	moved, failed, err := h.Files.MoveToTrash(c.Request.Context(), user, username, c.Param("hostId"), input.Paths)
	if err != nil {
		fileOpsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": len(moved) > 0 || len(failed) == 0, "moved": moved, "failed": failed})
}

func (h *FileOpsHandler) Restore(c *gin.Context) {
	user, _, ok := h.user(c)
	if !ok {
		return
	}
	item, err := h.Files.Restore(c.Request.Context(), user, c.Param("hostId"), c.Param("itemId"))
	if err != nil {
		fileOpsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": item.Original})
}

func (h *FileOpsHandler) Purge(c *gin.Context) {
	user, _, ok := h.user(c)
	if !ok {
		return
	}
	if err := h.Files.Purge(c.Request.Context(), user, c.Param("hostId"), c.Param("itemId")); err != nil {
		fileOpsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *FileOpsHandler) Grep(c *gin.Context) {
	user, _, ok := h.user(c)
	if !ok {
		return
	}
	var input struct {
		Dir        string `json:"dir"`
		Query      string `json:"query"`
		IgnoreCase bool   `json:"ignoreCase"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "enter a folder and the text to find"})
		return
	}
	hits, truncated, err := h.Files.Grep(c.Request.Context(), user, c.Param("hostId"), input.Dir, input.Query, input.IgnoreCase)
	if err != nil {
		fileOpsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "hits": hits, "truncated": truncated})
}

func (h *FileOpsHandler) Permissions(c *gin.Context) {
	user, _, ok := h.user(c)
	if !ok {
		return
	}
	var input struct {
		Paths     []string `json:"paths"`
		Mode      string   `json:"mode"`
		Owner     string   `json:"owner"`
		Group     string   `json:"group"`
		Recursive bool     `json:"recursive"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "pick paths and a mode or owner"})
		return
	}
	if err := h.Files.Permissions(c.Request.Context(), user, c.Param("hostId"), input.Paths, input.Mode, input.Owner, input.Group, input.Recursive); err != nil {
		fileOpsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *FileOpsHandler) Archive(c *gin.Context) {
	user, _, ok := h.user(c)
	if !ok {
		return
	}
	var input fileops.ArchiveRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "describe the archive job"})
		return
	}
	taskID, err := h.Files.StartArchive(user, c.Param("hostId"), input)
	if err != nil {
		fileOpsError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"success": true, "taskId": taskID})
}

func (h *FileOpsHandler) ListVersions(c *gin.Context) {
	user, _, ok := h.user(c)
	if !ok {
		return
	}
	versions, err := h.Files.ListVersions(c.Request.Context(), user, c.Param("hostId"), c.Query("path"))
	if err != nil {
		fileOpsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "versions": versions})
}

func (h *FileOpsHandler) SaveVersion(c *gin.Context) {
	user, username, ok := h.user(c)
	if !ok {
		return
	}
	var input struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "send the path and content"})
		return
	}
	version, created, err := h.Files.SaveVersion(c.Request.Context(), user, username, c.Param("hostId"), input.Path, input.Content)
	if err != nil {
		fileOpsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "created": created, "version": version})
}

func (h *FileOpsHandler) GetVersion(c *gin.Context) {
	user, _, ok := h.user(c)
	if !ok {
		return
	}
	version, err := h.Files.GetVersion(c.Request.Context(), user, c.Param("hostId"), c.Param("versionId"))
	if err != nil {
		fileOpsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "version": version})
}
