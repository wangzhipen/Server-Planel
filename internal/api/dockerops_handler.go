package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/dockerops"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// DockerOpsHandler serves volumes, network attachment, live limits, the
// cleanup wizard, engine events and container files.
type DockerOpsHandler struct {
	Docker *dockerops.Service
}

func RegisterDockerOpsRoutes(group *gin.RouterGroup, handler *DockerOpsHandler) {
	group.GET(generated.GinPath("docker.volumes"), handler.Volumes)
	group.POST(generated.GinPath("docker.volume.create"), handler.CreateVolume)
	group.DELETE(generated.GinPath("docker.volume.remove"), handler.RemoveVolume)
	group.POST(generated.GinPath("docker.network.attach"), handler.AttachNetwork)
	group.GET(generated.GinPath("docker.limits"), handler.Limits)
	group.PUT(generated.GinPath("docker.limits.update"), handler.UpdateLimits)
	group.GET(generated.GinPath("docker.cleanup"), handler.Cleanup)
	group.POST(generated.GinPath("docker.cleanup.run"), handler.Prune)
	group.GET(generated.GinPath("docker.image.scans"), handler.ImageScans)
	group.POST(generated.GinPath("docker.image.scan"), handler.StartImageScan)
	group.GET(generated.GinPath("docker.events"), handler.Events)
	group.GET(generated.GinPath("docker.files"), handler.Files)
	group.GET(generated.GinPath("docker.files.read"), handler.ReadFile)
	group.POST(generated.GinPath("docker.files.copy"), handler.CopyOut)
}

func (h *DockerOpsHandler) user(c *gin.Context) (hosts.User, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return hosts.User{}, false
	}
	if h == nil || h.Docker == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "docker tools are unavailable"})
		return hosts.User{}, false
	}
	return hosts.User{ID: principal.ID, Role: principal.Role}, true
}

func dockerOpsError(c *gin.Context, err error) {
	status := http.StatusBadGateway
	switch {
	case errors.Is(err, hosts.ErrDenied):
		status = http.StatusForbidden
	case errors.Is(err, hosts.ErrHostNotFound):
		status = http.StatusNotFound
	case errors.Is(err, dockerops.ErrInvalid), errors.Is(err, dockerops.ErrUnsupported):
		status = http.StatusBadRequest
	}
	c.JSON(status, gin.H{"success": false, "message": err.Error()})
}

func (h *DockerOpsHandler) Volumes(c *gin.Context) {
	user, ok := h.user(c)
	if !ok {
		return
	}
	volumes, err := h.Docker.Volumes(c.Request.Context(), user, c.Param("hostId"))
	if err != nil {
		dockerOpsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "volumes": volumes})
}

func (h *DockerOpsHandler) CreateVolume(c *gin.Context) {
	user, ok := h.user(c)
	if !ok {
		return
	}
	var input struct {
		Name   string `json:"name"`
		Driver string `json:"driver"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "enter a volume name"})
		return
	}
	if err := h.Docker.CreateVolume(c.Request.Context(), user, c.Param("hostId"), input.Name, input.Driver); err != nil {
		dockerOpsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *DockerOpsHandler) RemoveVolume(c *gin.Context) {
	user, ok := h.user(c)
	if !ok {
		return
	}
	if err := h.Docker.RemoveVolume(c.Request.Context(), user, c.Param("hostId"), c.Param("volumeName")); err != nil {
		dockerOpsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *DockerOpsHandler) AttachNetwork(c *gin.Context) {
	user, ok := h.user(c)
	if !ok {
		return
	}
	var input struct {
		Network   string `json:"network"`
		Container string `json:"container"`
		Connect   bool   `json:"connect"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "pick a network and a container"})
		return
	}
	if err := h.Docker.AttachNetwork(c.Request.Context(), user, c.Param("hostId"), input.Connect, input.Network, input.Container); err != nil {
		dockerOpsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *DockerOpsHandler) Limits(c *gin.Context) {
	user, ok := h.user(c)
	if !ok {
		return
	}
	limits, err := h.Docker.Limits(c.Request.Context(), user, c.Param("hostId"), c.Param("containerId"))
	if err != nil {
		dockerOpsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "limits": limits})
}

func (h *DockerOpsHandler) UpdateLimits(c *gin.Context) {
	user, ok := h.user(c)
	if !ok {
		return
	}
	var input dockerops.Limits
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "enter the new limits"})
		return
	}
	if err := h.Docker.UpdateLimits(c.Request.Context(), user, c.Param("hostId"), c.Param("containerId"), input); err != nil {
		dockerOpsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *DockerOpsHandler) Cleanup(c *gin.Context) {
	user, ok := h.user(c)
	if !ok {
		return
	}
	cleanup, err := h.Docker.CleanupPreview(c.Request.Context(), user, c.Param("hostId"))
	if err != nil {
		dockerOpsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "cleanup": cleanup})
}

func (h *DockerOpsHandler) Prune(c *gin.Context) {
	user, ok := h.user(c)
	if !ok {
		return
	}
	var input struct {
		Kinds     []string `json:"kinds"`
		AllImages bool     `json:"allImages"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "pick what to clean"})
		return
	}
	reclaimed, output, err := h.Docker.Prune(c.Request.Context(), user, c.Param("hostId"), input.Kinds, input.AllImages)
	if err != nil {
		dockerOpsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "reclaimed": reclaimed, "output": output})
}

func (h *DockerOpsHandler) Events(c *gin.Context) {
	user, ok := h.user(c)
	if !ok {
		return
	}
	var since time.Time
	if raw := c.Query("since"); raw != "" {
		seconds, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "since must be unix seconds"})
			return
		}
		since = time.Unix(seconds, 0)
	}
	events, err := h.Docker.Events(c.Request.Context(), user, c.Param("hostId"), since)
	if err != nil {
		dockerOpsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "events": events, "until": time.Now().UTC().Format(time.RFC3339)})
}

func (h *DockerOpsHandler) Files(c *gin.Context) {
	user, ok := h.user(c)
	if !ok {
		return
	}
	entries, dir, err := h.Docker.ListFiles(c.Request.Context(), user, c.Param("hostId"), c.Param("containerId"), c.Query("path"))
	if err != nil {
		dockerOpsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "path": dir, "entries": entries})
}

func (h *DockerOpsHandler) ReadFile(c *gin.Context) {
	user, ok := h.user(c)
	if !ok {
		return
	}
	content, truncated, err := h.Docker.ReadFile(c.Request.Context(), user, c.Param("hostId"), c.Param("containerId"), c.Query("path"))
	if err != nil {
		dockerOpsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "content": content, "truncated": truncated})
}

func (h *DockerOpsHandler) CopyOut(c *gin.Context) {
	user, ok := h.user(c)
	if !ok {
		return
	}
	var input struct {
		Path string `json:"path"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "pick a path in the container"})
		return
	}
	target, err := h.Docker.CopyOut(c.Request.Context(), user, c.Param("hostId"), c.Param("containerId"), input.Path)
	if err != nil {
		dockerOpsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "hostPath": target})
}

func (h *DockerOpsHandler) ImageScans(c *gin.Context) {
	user, ok := h.user(c)
	if !ok {
		return
	}
	scans, err := h.Docker.ImageScans(c.Request.Context(), user, c.Param("hostId"))
	if err != nil {
		dockerOpsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "scans": scans, "trivyImage": dockerops.TrivyImage})
}

func (h *DockerOpsHandler) StartImageScan(c *gin.Context) {
	user, ok := h.user(c)
	if !ok {
		return
	}
	var input struct {
		Image string `json:"image"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || input.Image == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "pick an image to scan"})
		return
	}
	scan, err := h.Docker.StartImageScan(c.Request.Context(), user, c.Param("hostId"), input.Image)
	if errors.Is(err, dockerops.ErrScanRunning) {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "这个镜像正在扫描", "scan": scan})
		return
	}
	if err != nil {
		dockerOpsError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"success": true, "scan": scan})
}
