package api

import (
	"errors"
	"net/http"
	"strings"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	core "github.com/dapenginfo/server-panel-v4/internal/deployment"
	deploymentservice "github.com/dapenginfo/server-panel-v4/internal/service/deployment"
	"github.com/gin-gonic/gin"
)

type DeploymentHandler struct{ service *deploymentservice.Service }

func NewDeploymentHandler(service *deploymentservice.Service) *DeploymentHandler {
	return &DeploymentHandler{service: service}
}

func RegisterDeploymentRoutes(group *gin.RouterGroup, handler *DeploymentHandler) {
	group.GET(generated.GinPath("deployments.catalog"), handler.Catalog)
	group.GET(generated.GinPath("deployments.list"), handler.List)
	group.POST(generated.GinPath("deployments.plan"), handler.Plan)
	group.POST(generated.GinPath("deployments.create"), handler.Create)
	group.GET(generated.GinPath("deployments.detail"), handler.Detail)
	group.GET(generated.GinPath("deployments.logs"), handler.Logs)
	group.POST(generated.GinPath("deployments.start"), handler.Start)
	group.POST(generated.GinPath("deployments.rollback"), handler.Rollback)
	group.POST(generated.GinPath("deployments.cancel"), handler.Cancel)
	group.POST(generated.GinPath("deployments.retry"), handler.Retry)
}

func (h *DeploymentHandler) Catalog(c *gin.Context) {
	items := h.service.Catalog()
	result := make([]gin.H, 0, len(items))
	for _, item := range items {
		result = append(result, mapManifest(item))
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "deployments": result})
}

func (h *DeploymentHandler) List(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	items, err := h.service.List(c.Request.Context(), actor)
	if err != nil {
		writeDeploymentError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "tasks": mapTasks(items)})
}

func (h *DeploymentHandler) Plan(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input generated.V8DeploymentPlanRequest
	if err := c.ShouldBindJSON(&input); err != nil || strings.TrimSpace(input.DeploymentID) == "" || strings.TrimSpace(input.HostID) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "部署计划参数无效"})
		return
	}
	manifest, environment, prerequisites, steps, warnings, err := h.service.Plan(c.Request.Context(), actor, input.DeploymentID, input.HostID)
	if err != nil {
		writeDeploymentError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "deployment": mapManifest(manifest), "environment": mapEnvironment(environment), "prerequisites": prerequisites, "steps": steps, "warnings": warnings, "requiresConfirmation": true})
}

func (h *DeploymentHandler) Create(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input generated.V8DeploymentCreateRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "部署任务参数无效"})
		return
	}
	task, err := h.service.Create(c.Request.Context(), actor, input.DeploymentID, input.HostID, input.Confirm)
	if err != nil {
		writeDeploymentError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "task": mapTask(task)})
}

func (h *DeploymentHandler) Detail(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	task, err := h.service.Get(c.Request.Context(), actor, c.Param("taskId"))
	if err != nil {
		writeDeploymentError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "task": mapTask(task)})
}

func (h *DeploymentHandler) Logs(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	logs, err := h.service.Logs(c.Request.Context(), actor, c.Param("taskId"))
	if err != nil {
		writeDeploymentError(c, err)
		return
	}
	result := make([]gin.H, 0, len(logs))
	for _, item := range logs {
		result = append(result, mapLog(item))
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "taskId": c.Param("taskId"), "logs": result})
}

func (h *DeploymentHandler) Start(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	task, err := h.service.Start(c.Request.Context(), actor, c.Param("taskId"))
	if err != nil {
		writeDeploymentError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "task": mapTask(task)})
}

func (h *DeploymentHandler) Rollback(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input generated.V8DeploymentConfirmRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "回滚确认参数无效"})
		return
	}
	task, err := h.service.Rollback(c.Request.Context(), actor, c.Param("taskId"), input.Confirm)
	if err != nil {
		writeDeploymentError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "task": mapTask(task)})
}

func (h *DeploymentHandler) Cancel(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	task, err := h.service.Cancel(c.Request.Context(), actor, c.Param("taskId"))
	if err != nil {
		writeDeploymentError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "task": mapTask(task)})
}

func (h *DeploymentHandler) Retry(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	task, err := h.service.Retry(c.Request.Context(), actor, c.Param("taskId"))
	if err != nil {
		writeDeploymentError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "task": mapTask(task)})
}

func mapManifest(item core.Manifest) gin.H {
	probes := make([]gin.H, 0, len(item.Health.Probes))
	for _, probe := range item.Health.Probes {
		probes = append(probes, gin.H{"type": probe.Type, "url": probe.URL, "method": probe.Method, "expectedStatus": probe.ExpectedStatus, "timeout": probe.Timeout, "interval": probe.Interval, "retries": probe.Retries})
	}
	return gin.H{"id": item.ID, "name": item.Name, "version": item.Version, "description": item.Description, "requirements": gin.H{"os": item.Requirements.OS, "packageManagers": item.Requirements.PackageManagers, "docker": item.Requirements.Docker}, "install": gin.H{"mode": item.Install.Mode, "software": item.Install.Software, "version": item.Install.Version, "composeFile": item.Install.ComposeFile}, "health": gin.H{"checks": item.Health.Checks, "service": item.Health.Service, "probes": probes}, "rollback": gin.H{"mode": item.Rollback.Mode, "description": item.Rollback.Description}}
}

func mapEnvironment(item core.Environment) gin.H {
	return gin.H{"os": item.OS, "osVersion": item.OSVersion, "architecture": item.Architecture, "packageManager": item.PackageManager, "dockerInstalled": item.DockerInstalled, "dockerRunning": item.DockerRunning, "dockerVersion": item.DockerVersion, "composeAvailable": item.ComposeAvailable, "composeCommand": item.ComposeCommand, "systemd": item.Systemd, "diskBytes": item.DiskBytes, "memoryBytes": item.MemoryBytes, "ports": item.Ports}
}

func mapTask(item core.Task) gin.H {
	return gin.H{"id": item.ID, "deploymentId": item.DeploymentID, "deploymentName": item.DeploymentName, "hostId": item.HostID, "status": item.Status, "phase": item.Phase, "progress": item.Progress, "error": item.Error, "rollbackAvailable": item.RollbackAvailable, "recoveryState": item.RecoveryState, "retryOf": item.RetryOf, "attempt": item.Attempt, "preState": mapPreState(item.PreState), "appliedSteps": mapAppliedSteps(item.AppliedSteps), "rollbackSteps": mapRollbackSteps(item.RollbackSteps), "createdAt": item.CreatedAt.UTC().Format("2006-01-02T15:04:05.999999999Z07:00"), "updatedAt": item.UpdatedAt.UTC().Format("2006-01-02T15:04:05.999999999Z07:00")}
}

func mapPreState(item core.PreState) gin.H {
	containers := make([]gin.H, 0, len(item.Containers))
	for _, container := range item.Containers {
		containers = append(containers, gin.H{"id": container.ID, "name": container.Name, "status": container.Status})
	}
	return gin.H{"deploymentType": item.DeploymentType, "package": gin.H{"known": item.Package.Known, "existed": item.Package.Existed, "version": item.Package.Version}, "service": gin.H{"known": item.Service.Known, "existed": item.Service.Existed, "running": item.Service.Running, "enabled": item.Service.Enabled}, "compose": gin.H{"known": item.Compose.Known, "existed": item.Compose.Existed, "workspaceExisted": item.Compose.WorkspaceExisted, "installed": item.Compose.Installed, "version": item.Compose.Version, "project": item.Compose.Project, "file": item.Compose.File}, "containers": containers, "filesCreated": item.FilesCreated, "directoriesCreated": item.DirectoriesCreated, "ports": item.Ports, "configuration": item.Configuration}
}

func mapAppliedSteps(items []core.AppliedStep) []gin.H {
	result := make([]gin.H, 0, len(items))
	for _, item := range items {
		result = append(result, gin.H{"id": item.ID, "type": item.Type, "executor": item.Executor, "target": item.Target, "action": item.Action, "payload": item.Payload, "order": item.Order, "status": item.Status, "result": item.Result})
	}
	return result
}

func mapRollbackSteps(items []core.RollbackStep) []gin.H {
	result := make([]gin.H, 0, len(items))
	for _, item := range items {
		result = append(result, gin.H{"id": item.ID, "type": item.Type, "executor": item.Executor, "target": item.Target, "action": item.Action, "payload": item.Payload, "order": item.Order, "status": item.Status, "result": item.Result})
	}
	return result
}
func mapTasks(items []core.Task) []gin.H {
	result := make([]gin.H, 0, len(items))
	for _, item := range items {
		result = append(result, mapTask(item))
	}
	return result
}
func mapLog(item core.Log) gin.H {
	return gin.H{"id": item.ID, "phase": item.Phase, "message": item.Message, "level": item.Level, "createdAt": item.CreatedAt.UTC().Format("2006-01-02T15:04:05.999999999Z07:00")}
}

func writeDeploymentError(c *gin.Context, err error) {
	status, message := http.StatusBadRequest, "部署运行时不可用"
	switch {
	case errors.Is(err, core.ErrPermissionDenied):
		status, message = http.StatusForbidden, "权限不足，无法执行部署"
	case errors.Is(err, core.ErrConfirmation):
		status, message = http.StatusBadRequest, "危险操作需要二次确认"
	case errors.Is(err, core.ErrPluginDisabled):
		status, message = http.StatusConflict, "部署插件未启用"
	case errors.Is(err, core.ErrTaskNotFound):
		status, message = http.StatusNotFound, "部署任务不存在"
	case errors.Is(err, core.ErrInvalidTask):
		status, message = http.StatusConflict, "当前任务状态不允许此操作"
	case errors.Is(err, core.ErrAgentOnly):
		status, message = http.StatusBadRequest, "部署仅支持 Agent 主机"
	case errors.Is(err, core.ErrInvalidManifest), errors.Is(err, core.ErrUnsupportedMode):
		status, message = http.StatusBadRequest, "部署清单无效"
	case errors.Is(err, core.ErrUnavailable), strings.Contains(strings.ToLower(err.Error()), "unavailable"):
		status, message = http.StatusServiceUnavailable, "部署 Agent 当前不可用"
	}
	c.JSON(status, gin.H{"success": false, "message": message})
}
