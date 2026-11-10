package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/gin-gonic/gin"
)

// Storage expansion and migration, long tasks, configs and secrets, and
// projects (step 5 of the K8s module).

func RegisterK8sOpsRoutes(group *gin.RouterGroup, handler *K8sHandler) {
	group.POST(generated.GinPath("k8s.expand"), handler.Expand)
	group.POST(generated.GinPath("k8s.migrate"), handler.Migrate)
	group.GET(generated.GinPath("k8s.tasks.list"), handler.Tasks)
	group.GET(generated.GinPath("k8s.nodes.joinInfo"), handler.NodeJoinInfo)
	group.POST(generated.GinPath("k8s.nodes.join"), handler.NodeJoin)
	group.POST(generated.GinPath("k8s.nodes.remove"), handler.NodeRemove)
	group.GET(generated.GinPath("k8s.upgrade.info"), handler.UpgradeInfo)
	group.POST(generated.GinPath("k8s.upgrade.start"), handler.UpgradeStart)
	group.POST(generated.GinPath("k8s.tasks.action"), handler.TaskAction)
	group.POST(generated.GinPath("k8s.secret.reveal"), handler.RevealSecret)
	group.POST(generated.GinPath("k8s.migrate.check"), handler.CheckMigration)
	group.GET(generated.GinPath("k8s.config.users"), handler.ConfigUsers)
	group.POST(generated.GinPath("k8s.config.plan"), handler.ConfigPlan)
	group.POST(generated.GinPath("k8s.config.apply"), handler.ConfigApply)
	group.GET(generated.GinPath("k8s.projects.list"), handler.Projects)
	group.POST(generated.GinPath("k8s.projects.plan"), handler.ProjectPlan)
	group.POST(generated.GinPath("k8s.projects.apply"), handler.ProjectApply)
	group.POST(generated.GinPath("k8s.projects.delete"), handler.ProjectDelete)
}

// writeChangeError maps pipeline errors to HTTP statuses.
func writeChangeError(c *gin.Context, err error, results any) {
	status := http.StatusBadGateway
	switch {
	case errors.Is(err, k8s.ErrConflict):
		status = http.StatusConflict
	case errors.Is(err, k8s.ErrDenied):
		status = http.StatusForbidden
	case errors.Is(err, k8s.ErrInvalid), errors.Is(err, k8s.ErrNotFound):
		status = http.StatusBadRequest
	case errors.Is(err, k8s.ErrUnavailable), errors.Is(err, k8s.ErrNotReady):
		status = http.StatusServiceUnavailable
	}
	c.JSON(status, gin.H{"success": false, "message": err.Error(), "results": results})
}

func badRequest(c *gin.Context, message string) {
	c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": message})
}

func (h *K8sHandler) Expand(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sExpandInput
	if err := c.ShouldBindJSON(&input); err != nil || (!input.Preview && input.Digest == "") {
		badRequest(c, "preview the change first")
		return
	}
	result, err := h.service.Expand(c.Request.Context(), actor, c.Param("clusterId"), input.Namespace, input.Name, strings.TrimSpace(input.Size), input.Preview, k8s.ApplyInput{Digest: input.Digest, Confirmed: input.Confirmed, TakeOver: input.TakeOver})
	if err != nil {
		writeChangeError(c, err, result.Results)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "plan": result.Plan, "results": result.Results})
}

// NodeJoinInfo lists a K3s cluster's nodes and the server addresses a new
// node can join through.
func (h *K8sHandler) NodeJoinInfo(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	info, err := h.service.NodeJoinInfo(c.Request.Context(), actor, c.Param("clusterId"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "info": info})
}

// NodeJoin starts adding a panel host to the cluster as a K3s node.
func (h *K8sHandler) NodeJoin(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sNodeJoinInput
	if err := c.ShouldBindJSON(&input); err != nil {
		badRequest(c, "invalid request")
		return
	}
	params := k8s.JoinParams{HostID: input.HostID, Address: input.Address, Replace: input.Replace, Role: input.Role}
	task, err := h.service.StartNodeJoin(c.Request.Context(), actor, c.Param("clusterId"), params)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"success": true, "task": task})
}

// NodeRemove starts removing a worker node.
func (h *K8sHandler) NodeRemove(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sNodeRemoveInput
	if err := c.ShouldBindJSON(&input); err != nil {
		badRequest(c, "invalid request")
		return
	}
	params := k8s.RemoveParams{Node: input.Node, HostID: input.HostID}
	task, err := h.service.StartNodeRemove(c.Request.Context(), actor, c.Param("clusterId"), params)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"success": true, "task": task})
}

func (h *K8sHandler) Migrate(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	params, ok := migrateParams(c)
	if !ok {
		return
	}
	task, err := h.service.StartMigration(c.Request.Context(), actor, c.Param("clusterId"), params)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"success": true, "task": task})
}

func migrateParams(c *gin.Context) (k8s.MigrateParams, bool) {
	var input generated.V8K8sMigrateInput
	if err := c.ShouldBindJSON(&input); err != nil {
		badRequest(c, "invalid request")
		return k8s.MigrateParams{}, false
	}
	params := k8s.MigrateParams{
		Kind: input.Kind, Namespace: input.Namespace, Workload: input.Workload, Volume: input.Volume,
		TargetClass: input.TargetClass, TargetSize: strings.TrimSpace(input.TargetSize), Checksum: input.Checksum, CopyData: input.CopyData,
		TargetNode: strings.TrimSpace(input.TargetNode),
	}
	if text := strings.TrimSpace(input.StartAt); text != "" {
		at, err := time.Parse(time.RFC3339, text)
		if err != nil {
			badRequest(c, "startAt must be an RFC 3339 time")
			return params, false
		}
		params.StartAt = at
	}
	return params, true
}

func (h *K8sHandler) CheckMigration(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	params, ok := migrateParams(c)
	if !ok {
		return
	}
	check, err := h.service.CheckMigration(c.Request.Context(), actor, c.Param("clusterId"), params)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "check": check})
}

func (h *K8sHandler) Tasks(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	tasks, err := h.service.Tasks(c.Request.Context(), actor, c.Param("clusterId"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "tasks": tasks})
}

func (h *K8sHandler) TaskAction(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	task, err := h.service.TaskAction(c.Request.Context(), actor, c.Param("clusterId"), c.Param("taskId"), c.Param("action"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "task": task})
}

func (h *K8sHandler) RevealSecret(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sRevealInput
	if err := c.ShouldBindJSON(&input); err != nil {
		badRequest(c, "invalid request")
		return
	}
	value, err := h.service.RevealSecret(c.Request.Context(), actor, c.Param("clusterId"), input.Namespace, input.Name, input.Key)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "value": value})
}

func (h *K8sHandler) ConfigUsers(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	users, err := h.service.ConfigUsers(c.Request.Context(), actor, c.Param("clusterId"), c.Query("kind"), c.Query("namespace"), c.Query("name"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	if users == nil {
		users = []k8s.ConfigUser{}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "users": users})
}

func configInput(input generated.V8K8sConfigInput) k8s.ConfigInput {
	set := map[string]string{}
	for key, value := range input.Set {
		set[key] = fmt.Sprint(value)
	}
	return k8s.ConfigInput{Kind: input.Kind, Namespace: input.Namespace, Name: input.Name, Type: input.Type, Set: set, Remove: input.Remove, Redeploy: input.Redeploy}
}

func (h *K8sHandler) ConfigPlan(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sConfigInput
	if err := c.ShouldBindJSON(&input); err != nil {
		badRequest(c, "invalid request")
		return
	}
	objects, err := h.service.ConfigObjects(c.Request.Context(), actor, c.Param("clusterId"), configInput(input))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	plan, err := h.service.Plan(c.Request.Context(), actor, c.Param("clusterId"), objects)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "plan": plan})
}

func (h *K8sHandler) ConfigApply(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sConfigInput
	if err := c.ShouldBindJSON(&input); err != nil || input.Digest == "" {
		badRequest(c, "preview the change first")
		return
	}
	config := configInput(input)
	objects, err := h.service.ConfigObjects(c.Request.Context(), actor, c.Param("clusterId"), config)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	results, err := h.service.Apply(c.Request.Context(), actor, c.Param("clusterId"), k8s.ApplyInput{Objects: objects, Digest: input.Digest, Confirmed: input.Confirmed, TakeOver: input.TakeOver, Action: "k8s.config.save"})
	if err == nil {
		err = h.service.RemoveConfigKeys(c.Request.Context(), actor, c.Param("clusterId"), config.Kind, config.Namespace, config.Name, config.Remove)
	}
	if err != nil {
		writeChangeError(c, err, results)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "results": results})
}

func (h *K8sHandler) Projects(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	projects, err := h.service.Projects(c.Request.Context(), actor, c.Param("clusterId"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "projects": projects})
}

func projectInput(input generated.V8K8sProjectInput) k8s.ProjectInput {
	text := func(values map[string]any, key string) string {
		if value, ok := values[key]; ok && value != nil {
			return strings.TrimSpace(fmt.Sprint(value))
		}
		return ""
	}
	out := k8s.ProjectInput{Name: strings.TrimSpace(input.Name),
		Quota:    k8s.Quota{CPU: text(input.Quota, "cpu"), Memory: text(input.Quota, "memory"), Pods: text(input.Quota, "pods"), Storage: text(input.Quota, "storage")},
		Defaults: k8s.Defaults{CPURequest: text(input.Defaults, "cpuRequest"), MemoryRequest: text(input.Defaults, "memoryRequest"), CPULimit: text(input.Defaults, "cpuLimit"), MemoryLimit: text(input.Defaults, "memoryLimit")}}
	for _, member := range input.Members {
		out.Members = append(out.Members, k8s.Member{Username: text(member, "username"), Role: text(member, "role"), Secrets: text(member, "secrets") == "true"})
	}
	return out
}

func (h *K8sHandler) ProjectPlan(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sProjectInput
	if err := c.ShouldBindJSON(&input); err != nil {
		badRequest(c, "invalid request")
		return
	}
	objects, removals, err := h.service.ProjectObjects(c.Request.Context(), actor, c.Param("clusterId"), projectInput(input))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	plan, err := h.service.Plan(c.Request.Context(), actor, c.Param("clusterId"), objects)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "plan": plan, "removals": removals})
}

func (h *K8sHandler) ProjectApply(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sProjectInput
	if err := c.ShouldBindJSON(&input); err != nil || input.Digest == "" {
		badRequest(c, "preview the change first")
		return
	}
	project := projectInput(input)
	objects, removals, err := h.service.ProjectObjects(c.Request.Context(), actor, c.Param("clusterId"), project)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	results, err := h.service.Apply(c.Request.Context(), actor, c.Param("clusterId"), k8s.ApplyInput{Objects: objects, Digest: input.Digest, Confirmed: input.Confirmed, TakeOver: input.TakeOver, Action: "k8s.project.save"})
	if err == nil {
		err = h.service.SyncProjectRemovals(c.Request.Context(), actor, c.Param("clusterId"), project.Name, removals, project.Members)
	}
	if err != nil {
		writeChangeError(c, err, results)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "results": results})
}

func (h *K8sHandler) ProjectDelete(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sProjectDelete
	if err := c.ShouldBindJSON(&input); err != nil {
		badRequest(c, "invalid request")
		return
	}
	if err := h.service.DeleteProject(c.Request.Context(), actor, c.Param("clusterId"), input.Name, input.ConfirmName); err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// UpgradeInfo lists the cluster's K3s versions and the releases it can move to.
func (h *K8sHandler) UpgradeInfo(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	info, err := h.service.UpgradeInfo(c.Request.Context(), actor, c.Param("clusterId"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "info": info})
}

// UpgradeStart starts upgrading the cluster's K3s.
func (h *K8sHandler) UpgradeStart(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sUpgradeInput
	if err := c.ShouldBindJSON(&input); err != nil {
		badRequest(c, "invalid request")
		return
	}
	params := k8s.UpgradeParams{Version: input.Version}
	for _, agent := range input.Agents {
		node, _ := agent["node"].(string)
		hostID, _ := agent["hostId"].(string)
		params.Agents = append(params.Agents, k8s.UpgradeAgent{Node: node, HostID: hostID})
	}
	task, err := h.service.StartUpgrade(c.Request.Context(), actor, c.Param("clusterId"), params)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"success": true, "task": task})
}
