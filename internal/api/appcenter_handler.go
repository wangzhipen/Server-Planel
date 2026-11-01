package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	coreapp "github.com/dapenginfo/server-panel-v4/internal/appcenter"
	appservice "github.com/dapenginfo/server-panel-v4/internal/service/appcenter"
	"github.com/gin-gonic/gin"
)

type AppCenterHandler struct{ service *appservice.Service }

func NewAppCenterHandler(service *appservice.Service) *AppCenterHandler {
	return &AppCenterHandler{service: service}
}

func RegisterAppCenterRoutes(group *gin.RouterGroup, handler *AppCenterHandler) {
	group.GET(generated.GinPath("apps.catalog"), handler.Catalog)
	group.GET(generated.GinPath("apps.detail"), handler.Detail)
	group.POST(generated.GinPath("apps.preflight"), handler.Preflight)
	group.POST(generated.GinPath("apps.install"), handler.Install)
	group.GET(generated.GinPath("apps.instances"), handler.Instances)
	group.GET(generated.GinPath("apps.instance.detail"), handler.Instance)
	group.GET(generated.GinPath("apps.instance.logs"), handler.Logs)
	group.POST(generated.GinPath("apps.instance.action"), handler.Action)
	group.PATCH(generated.GinPath("apps.instance.config"), handler.Config)
	group.POST(generated.GinPath("apps.instance.upgrade"), handler.Upgrade)
	group.POST(generated.GinPath("apps.instance.rollback"), handler.Rollback)
	group.POST(generated.GinPath("apps.instance.uninstall"), handler.Uninstall)
	group.GET(generated.GinPath("apps.instance.deployments"), handler.Deployments)
}

func (h *AppCenterHandler) Catalog(c *gin.Context) {
	items, err := h.service.ListTemplates(c.Request.Context(), c.Query("q"), c.Query("category"))
	if err != nil {
		writeAppError(c, err)
		return
	}
	result := make([]gin.H, 0, len(items))
	for _, item := range items {
		result = append(result, templateSummary(item))
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "templates": result})
}

func (h *AppCenterHandler) Detail(c *gin.Context) {
	item, err := h.service.GetTemplate(c.Request.Context(), c.Param("templateId"))
	if err != nil {
		writeAppError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "template": templateDetail(item)})
}

func (h *AppCenterHandler) Preflight(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input generated.V8AppPreflightRequest
	if err := c.ShouldBindJSON(&input); err != nil || input.TemplateId == "" || input.HostID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "应用预检参数无效"})
		return
	}
	ports, err := numberMap(input.Ports)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "应用端口参数无效"})
		return
	}
	result, err := h.service.Preflight(c.Request.Context(), actor, input.TemplateId, input.HostID, ports)
	if err != nil {
		writeAppError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "preflight": result})
}

func (h *AppCenterHandler) Install(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input generated.V8AppInstallRequest
	if err := c.ShouldBindJSON(&input); err != nil || input.TemplateId == "" || input.HostID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "应用安装参数无效"})
		return
	}
	ports, err := numberMap(input.Ports)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "应用端口参数无效"})
		return
	}
	volumes, err := stringMap(input.Volumes)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "应用数据目录参数无效"})
		return
	}
	instance, deployment, err := h.service.Install(c.Request.Context(), actor, appservice.InstallInput{TemplateID: input.TemplateId, HostID: input.HostID, Name: input.Name, Values: input.Values, Ports: ports, Volumes: volumes, Confirm: input.Confirm})
	if err != nil {
		writeAppError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "instance": instanceJSON(instance), "deployment": deploymentJSON(deployment)})
}

func (h *AppCenterHandler) Instances(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	items, err := h.service.ListInstances(c.Request.Context(), actor, c.Query("hostId"), c.Query("status"), c.Query("category"))
	if err != nil {
		writeAppError(c, err)
		return
	}
	result := make([]gin.H, 0, len(items))
	for _, item := range items {
		result = append(result, instanceJSON(item))
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "instances": result})
}

func (h *AppCenterHandler) Instance(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	item, err := h.service.GetInstance(c.Request.Context(), actor, c.Param("instanceId"))
	if err != nil {
		writeAppError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "instance": instanceJSON(item)})
}

func (h *AppCenterHandler) Logs(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	tail, _ := strconv.Atoi(c.DefaultQuery("tail", "200"))
	logs, err := h.service.Logs(c.Request.Context(), actor, c.Param("instanceId"), tail)
	if err != nil {
		writeAppError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "instanceId": c.Param("instanceId"), "logs": logs})
}

func (h *AppCenterHandler) Action(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input generated.V8AppActionRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "应用操作参数无效"})
		return
	}
	item, deployment, err := h.service.Action(c.Request.Context(), actor, c.Param("instanceId"), appservice.ActionInput{Action: input.Action, Confirm: input.Confirm})
	if err != nil {
		writeAppError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "instance": instanceJSON(item), "deployment": deploymentJSON(deployment)})
}

func (h *AppCenterHandler) Config(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input generated.V8AppConfigUpdateRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "应用配置参数无效"})
		return
	}
	ports, err := numberMap(input.Ports)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "应用端口参数无效"})
		return
	}
	volumes, err := stringMap(input.Volumes)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "应用数据目录参数无效"})
		return
	}
	item, err := h.service.UpdateConfig(c.Request.Context(), actor, c.Param("instanceId"), appservice.ConfigUpdateInput{Values: input.Values, Ports: ports, Volumes: volumes, Confirm: input.Confirm})
	if err != nil {
		writeAppError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "instance": instanceJSON(item)})
}

func (h *AppCenterHandler) Upgrade(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input generated.V8AppUpgradeRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "升级确认参数无效"})
		return
	}
	item, deployment, err := h.service.Upgrade(c.Request.Context(), actor, c.Param("instanceId"), input.Confirm)
	if err != nil {
		writeAppError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "instance": instanceJSON(item), "deployment": deploymentJSON(deployment)})
}

func (h *AppCenterHandler) Rollback(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input generated.V8AppConfirmRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "回滚确认参数无效"})
		return
	}
	item, deployment, err := h.service.Rollback(c.Request.Context(), actor, c.Param("instanceId"), input.Confirm)
	if err != nil {
		writeAppError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "instance": instanceJSON(item), "deployment": deploymentJSON(deployment)})
}

func (h *AppCenterHandler) Uninstall(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input generated.V8AppUninstallRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "卸载确认参数无效"})
		return
	}
	item, deployment, err := h.service.Uninstall(c.Request.Context(), actor, c.Param("instanceId"), input.Confirm, input.DeleteData, input.DeleteDataConfirm)
	if err != nil {
		writeAppError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "instance": instanceJSON(item), "deployment": deploymentJSON(deployment)})
}

func (h *AppCenterHandler) Deployments(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	items, err := h.service.Deployments(c.Request.Context(), actor, c.Param("instanceId"))
	if err != nil {
		writeAppError(c, err)
		return
	}
	result := make([]gin.H, 0, len(items))
	for _, item := range items {
		result = append(result, deploymentJSON(item))
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "deployments": result})
}

func templateSummary(item coreapp.AppTemplate) gin.H {
	return gin.H{"id": item.ID, "slug": item.Slug, "name": item.Name, "description": item.Description, "category": item.Category, "icon": item.Icon, "publisher": item.Publisher, "official": item.Official, "runtimeType": item.RuntimeType, "version": item.CurrentVersion().Version, "installedCount": 0}
}
func templateDetail(item coreapp.AppTemplate) gin.H {
	return gin.H{"id": item.ID, "slug": item.Slug, "name": item.Name, "description": item.Description, "category": item.Category, "icon": item.Icon, "publisher": item.Publisher, "official": item.Official, "runtimeType": item.RuntimeType, "architecture": item.Architecture, "supportedOS": item.SupportedOS, "requiredCapabilities": item.RequiredCapabilities, "minimumResources": item.MinimumResources, "ports": item.Ports, "volumes": item.Volumes, "variables": item.Variables, "secrets": secretFieldMetadata(item.Secrets), "healthCheck": item.HealthCheck, "dependencies": item.Dependencies, "versions": item.Versions, "deployment": gin.H{"manifestId": item.Deployment.ManifestID, "composeFile": item.Deployment.ComposeFile, "projectPrefix": item.Deployment.ProjectPrefix, "labels": item.Deployment.Labels}, "upgradePolicy": item.UpgradePolicy, "uninstallPolicy": item.UninstallPolicy}
}
func secretFieldMetadata(items []coreapp.ConfigField) []gin.H {
	result := make([]gin.H, 0, len(items))
	for _, item := range items {
		result = append(result, gin.H{"key": item.Key, "label": item.Label, "description": item.Description, "type": item.Type, "required": item.Required, "mutable": item.Mutable, "configured": false, "default": nil, "options": item.Options})
	}
	return result
}
func instanceJSON(item coreapp.AppInstance) gin.H {
	return gin.H{"id": item.ID, "templateId": item.TemplateID, "templateVersion": item.TemplateVersion, "name": item.Name, "hostId": item.HostID, "deploymentTaskId": item.DeploymentTaskID, "status": item.Status, "runtimeType": item.RuntimeType, "composeProject": item.ComposeProject, "composeFile": item.ComposeFile, "ports": item.Ports, "volumes": item.Volumes, "configuration": item.Configuration, "health": item.Health, "createdAt": item.CreatedAt, "updatedAt": item.UpdatedAt}
}
func deploymentJSON(item coreapp.AppDeployment) gin.H {
	return gin.H{"id": item.ID, "instanceId": item.InstanceID, "taskId": item.TaskID, "operation": item.Operation, "fromVersion": item.FromVersion, "toVersion": item.ToVersion, "status": item.Status, "error": item.Error, "createdAt": item.CreatedAt, "updatedAt": item.UpdatedAt}
}

func numberMap(input map[string]any) (map[string]int, error) {
	result := map[string]int{}
	for key, value := range input {
		switch item := value.(type) {
		case float64:
			if item != float64(int(item)) || item < 1 || item > 65535 {
				return nil, errors.New("invalid port")
			}
			result[key] = int(item)
		case int:
			if item < 1 || item > 65535 {
				return nil, errors.New("invalid port")
			}
			result[key] = item
		case string:
			parsed, err := strconv.Atoi(strings.TrimSpace(item))
			if err != nil || parsed < 1 || parsed > 65535 {
				return nil, errors.New("invalid port")
			}
			result[key] = parsed
		default:
			return nil, errors.New("invalid port")
		}
	}
	return result, nil
}
func stringMap(input map[string]any) (map[string]string, error) {
	result := map[string]string{}
	for key, value := range input {
		if text, ok := value.(string); ok {
			result[key] = text
			continue
		}
		return nil, errors.New("invalid volume")
	}
	return result, nil
}

func writeAppError(c *gin.Context, err error) {
	status, message := http.StatusBadRequest, "应用中心请求失败"
	switch {
	case errors.Is(err, coreapp.ErrPermissionDenied):
		status, message = http.StatusForbidden, "权限不足，无法执行应用操作"
	case errors.Is(err, coreapp.ErrConfirmation):
		message = "危险操作需要二次确认"
	case errors.Is(err, coreapp.ErrTemplateNotFound), errors.Is(err, coreapp.ErrInstanceNotFound):
		status, message = http.StatusNotFound, "应用资源不存在"
	case errors.Is(err, coreapp.ErrPreflightBlocked):
		status, message = http.StatusConflict, "主机预检未通过，无法安装"
	case errors.Is(err, coreapp.ErrNoNewerVersion):
		status, message = http.StatusConflict, "已是最新版本"
	case errors.Is(err, coreapp.ErrNoRollbackTarget):
		status, message = http.StatusConflict, "没有可回滚的旧版本；修改配置请再次编辑配置"
	case errors.Is(err, coreapp.ErrUnsupported), strings.Contains(strings.ToLower(err.Error()), "compose workspace"):
		status, message = http.StatusUnprocessableEntity, "当前应用运行时不支持此操作"
	case errors.Is(err, coreapp.ErrConflict):
		status, message = http.StatusConflict, "应用资源存在冲突"
	case errors.Is(err, coreapp.ErrInvalidConfiguration):
		status, message = http.StatusUnprocessableEntity, "配置无效；请检查必填项和端口"
	case strings.Contains(strings.ToLower(err.Error()), "unavailable"):
		status, message = http.StatusServiceUnavailable, "应用运行时当前不可用"
	}
	c.JSON(status, gin.H{"success": false, "message": message})
}
