package api

import (
	"fmt"
	"net/http"
	"strings"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/gin-gonic/gin"
)

// K8s backups, restores, schedules and S3 targets (step 7).

func RegisterK8sBackupRoutes(group *gin.RouterGroup, handler *K8sHandler) {
	group.GET(generated.GinPath("k8s.backups.list"), handler.Backups)
	group.POST(generated.GinPath("k8s.backups.start"), handler.StartBackup)
	group.POST(generated.GinPath("k8s.backups.delete"), handler.DeleteBackup)
	group.POST(generated.GinPath("k8s.backups.restore"), handler.Restore)
	group.POST(generated.GinPath("k8s.backups.schedule"), handler.SaveSchedule)
	group.POST(generated.GinPath("k8s.backups.schedule.delete"), handler.DeleteSchedule)
	group.POST(generated.GinPath("k8s.backups.target"), handler.SaveTarget)
	group.POST(generated.GinPath("k8s.backups.target.delete"), handler.DeleteTarget)
}

func (h *K8sHandler) Backups(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	backups, err := h.service.Backups(ctx, actor)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	schedules, err := h.service.Schedules(ctx, actor)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	targets, err := h.service.Targets(ctx, actor)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "backups": backups, "schedules": schedules, "targets": targets, "local": h.service.BackupRoot != ""})
}

func (h *K8sHandler) StartBackup(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sBackupInput
	if err := c.ShouldBindJSON(&input); err != nil {
		badRequest(c, "invalid request")
		return
	}
	backup, task, err := h.service.StartBackup(c.Request.Context(), actor, c.Param("clusterId"), k8s.BackupInput{Namespace: strings.TrimSpace(input.Namespace), Target: input.Target, Quiesce: input.Quiesce, Snapshot: input.Snapshot})
	if err != nil {
		writeChangeError(c, err, nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "backup": backup, "task": task})
}

func (h *K8sHandler) DeleteBackup(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sIDInput
	if err := c.ShouldBindJSON(&input); err != nil {
		badRequest(c, "invalid request")
		return
	}
	if err := h.service.DeleteBackup(c.Request.Context(), actor, input.ID); err != nil {
		writeChangeError(c, err, nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *K8sHandler) Restore(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sRestoreInput
	if err := c.ShouldBindJSON(&input); err != nil {
		badRequest(c, "invalid request")
		return
	}
	mapping := map[string]string{}
	for from, to := range input.StorageMap {
		mapping[from] = strings.TrimSpace(fmt.Sprint(to))
	}
	task, err := h.service.StartRestore(c.Request.Context(), actor, c.Param("clusterId"), k8s.RestoreParams{BackupID: input.BackupId, Namespace: strings.TrimSpace(input.Namespace), StorageMap: mapping})
	if err != nil {
		writeChangeError(c, err, nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "task": task})
}

func (h *K8sHandler) SaveSchedule(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sScheduleInput
	if err := c.ShouldBindJSON(&input); err != nil {
		badRequest(c, "invalid request")
		return
	}
	schedule, err := h.service.SaveSchedule(c.Request.Context(), actor, c.Param("clusterId"), k8s.BackupSchedule{ID: input.ID, Namespace: strings.TrimSpace(input.Namespace), Target: input.Target,
		EveryHours: int(input.EveryHours), At: strings.TrimSpace(input.At), Keep: int(input.Keep), Quiesce: input.Quiesce, Snapshot: input.Snapshot, Enabled: input.Enabled})
	if err != nil {
		writeChangeError(c, err, nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "schedule": schedule})
}

func (h *K8sHandler) DeleteSchedule(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sIDInput
	if err := c.ShouldBindJSON(&input); err != nil {
		badRequest(c, "invalid request")
		return
	}
	if err := h.service.DeleteSchedule(c.Request.Context(), actor, input.ID); err != nil {
		writeChangeError(c, err, nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *K8sHandler) SaveTarget(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sTargetInput
	if err := c.ShouldBindJSON(&input); err != nil {
		badRequest(c, "invalid request")
		return
	}
	target, err := h.service.SaveTarget(c.Request.Context(), actor, k8s.BackupTarget{ID: input.ID, Name: input.Name, Endpoint: input.Endpoint, Region: strings.TrimSpace(input.Region),
		Bucket: strings.TrimSpace(input.Bucket), Prefix: input.Prefix, AccessKey: strings.TrimSpace(input.AccessKey), PathStyle: input.PathStyle}, input.SecretKey)
	if err != nil {
		writeChangeError(c, err, nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "target": target})
}

func (h *K8sHandler) DeleteTarget(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	var input generated.V8K8sIDInput
	if err := c.ShouldBindJSON(&input); err != nil {
		badRequest(c, "invalid request")
		return
	}
	if err := h.service.DeleteTarget(c.Request.Context(), actor, input.ID); err != nil {
		writeChangeError(c, err, nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
