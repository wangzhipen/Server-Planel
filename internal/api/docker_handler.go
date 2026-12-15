package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	core "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	dockerservice "github.com/dapenginfo/server-panel-v4/internal/service/docker"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/gin-gonic/gin"
)

type DockerHandler struct {
	service *dockerservice.Service
}

func NewDockerHandler(service *dockerservice.Service) *DockerHandler {
	return &DockerHandler{service: service}
}

func RegisterDockerRoutes(group *gin.RouterGroup, handler *DockerHandler) {
	group.GET(generated.GinPath("docker.snapshot"), handler.Snapshot)
	group.GET(generated.GinPath("docker.logs"), handler.Logs)
	group.POST(generated.GinPath("docker.action"), handler.Action)
}

func (h *DockerHandler) Snapshot(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	snapshot, err := h.service.Snapshot(c.Request.Context(), actor, c.Param("hostId"))
	if err != nil {
		writeDockerServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, mapDockerSnapshot(snapshot))
}

func (h *DockerHandler) Logs(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	tail := 200
	if value := strings.TrimSpace(c.Query("tail")); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid tail"})
			return
		}
		tail = parsed
	}
	logs, err := h.service.Logs(c.Request.Context(), actor, c.Param("hostId"), c.Query("containerId"), tail)
	if err != nil {
		writeDockerServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, generated.V8DockerLogs{Success: true, Logs: logs, Tail: tail})
}

func (h *DockerHandler) Action(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var request protocol.DockerRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid Docker request"})
		return
	}
	// The recycle bin's read keeps a container's environment; it runs only
	// inside a delete, never on its own.
	if strings.EqualFold(strings.TrimSpace(request.Action), core.RecoveryInspectAction) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid Docker request"})
		return
	}
	if dockerservice.IsTrackedMutation(request.Action) {
		task, err := h.service.SubmitMutation(c.Request.Context(), actor, c.Param("hostId"), request)
		if err != nil {
			writeDockerServiceError(c, err)
			return
		}
		// This means the durable work was accepted, never that the Docker
		// operation has completed. Task Center owns the final verified outcome.
		c.JSON(http.StatusAccepted, generated.V8DockerActionResult{Success: true, Response: map[string]any{"accepted": true}, Task: mapDockerTask(task)})
		return
	}
	response, err := h.service.Action(c.Request.Context(), actor, c.Param("hostId"), request)
	if err != nil {
		writeDockerServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, generated.V8DockerActionResult{Success: true, Response: map[string]any{"docker": response}, Task: map[string]any{}})
}

func mapDockerTask(task taskcenter.Task) map[string]any {
	return map[string]any{"id": task.ID, "source": task.Source, "hostId": task.HostID, "name": task.Name, "status": task.Status, "progress": task.Progress, "message": task.Message, "createdAt": task.CreatedAt}
}

func mapDockerSnapshot(snapshot core.Snapshot) generated.V8DockerSnapshot {
	containers := make([]generated.V8DockerContainer, 0, len(snapshot.Containers))
	for _, item := range snapshot.Containers {
		containers = append(containers, generated.V8DockerContainer{ID: item.ID, HostID: item.HostID, ContainerID: item.ContainerID, Name: item.Name, Image: item.Image, Status: item.Status, Ports: item.Ports, Managed: item.Managed, StartedAt: item.StartedAt, FinishedAt: item.FinishedAt})
	}
	images := make([]generated.V8DockerImage, 0, len(snapshot.Images))
	for _, item := range snapshot.Images {
		images = append(images, generated.V8DockerImage{ID: item.ID, HostID: item.HostID, ImageID: item.ImageID, Repository: item.Repository, Tag: item.Tag, Size: item.Size})
	}
	return generated.V8DockerSnapshot{Success: true, Source: snapshot.Host.AccessMode, AccessMode: snapshot.Host.AccessMode, Host: generated.V8DockerHost{ID: snapshot.Host.ID, HostID: snapshot.Host.HostID, DockerVersion: snapshot.Host.DockerVersion, ComposeVersion: snapshot.Host.ComposeVersion, AccessMode: snapshot.Host.AccessMode, Status: snapshot.Host.Status, Installed: snapshot.Host.Installed, Running: snapshot.Host.Running, WriteReady: snapshot.Host.WriteReady}, Containers: containers, Images: images}
}

func writeDockerServiceError(c *gin.Context, err error) {
	status := http.StatusBadGateway
	// Say what went wrong: a bare "unavailable" left nobody able to act on it.
	message := dockerFailure(err)
	switch {
	case errors.Is(err, hosts.ErrDenied), errors.Is(err, core.ErrDenied):
		status, message = http.StatusForbidden, "host access denied"
	case errors.Is(err, core.ErrInvalid):
		status, message = http.StatusBadRequest, "invalid docker request"
	case errors.Is(err, core.ErrSocketDenied):
		// This is a target-side capability/privilege issue, not a denial of
		// the user's authorization to the host. Keep it out of the 403 path so
		// host-scoped frontend clients do not discard the selected host.
		status, message = http.StatusServiceUnavailable, "Docker access denied for the host SSH account; configure a restricted Docker broker"
	case strings.HasPrefix(strings.TrimSpace(err.Error()), "Compose broker rejected acceptance file"):
		status, message = http.StatusBadRequest, "Compose file failed broker safety validation; verify the acceptance path, owner, permissions, and restricted service profile"
	case agentOffline(err):
		writeAgentOffline(c)
		return
	case errors.Is(err, core.ErrUnavailable), errors.Is(err, core.ErrAgentUnavailable), errors.Is(err, core.ErrBrokerUnavailable):
		status, message = http.StatusServiceUnavailable, "docker access unavailable"
	}
	c.JSON(status, gin.H{"success": false, "message": message})
}

// dockerFailure is the host's own reason, first line only, secrets hidden and
// short enough for the page to show it.
func dockerFailure(err error) string {
	reason := audit.Reason(err.Error(), 140)
	if reason == "" {
		return "docker operation failed"
	}
	return "docker operation failed: " + reason
}
