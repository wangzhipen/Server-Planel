package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
)

type BackupHandler struct{ service *backupcenter.Service }

func NewBackupHandler(service *backupcenter.Service) *BackupHandler {
	return &BackupHandler{service: service}
}

func RegisterBackupRoutes(group *gin.RouterGroup, handler *BackupHandler) {
	group.GET(generated.GinPath("backups.overview"), handler.Overview)
	group.GET(generated.GinPath("backups.artifacts"), handler.Artifacts)
	group.GET(generated.GinPath("backups.artifact.detail"), handler.Artifact)
	group.GET(generated.GinPath("backups.artifact.download"), handler.DownloadArtifact)
	group.POST(generated.GinPath("backups.artifact.create"), handler.CreateArtifact)
	group.POST(generated.GinPath("backups.artifact.verify"), handler.VerifyArtifact)
	group.DELETE(generated.GinPath("backups.artifact.delete"), handler.DeleteArtifact)
	group.POST(generated.GinPath("backups.preflight"), handler.Preflight)
	group.POST(generated.GinPath("backups.plan"), handler.Plan)
	group.POST(generated.GinPath("backups.restore.plan"), handler.RestorePlan)
	group.POST(generated.GinPath("backups.restore.execute"), handler.ExecuteRestore)
	group.GET(generated.GinPath("backups.restore.detail"), handler.RestoreDetail)
	group.POST(generated.GinPath("backups.task.cancel"), handler.CancelTask)
	group.POST(generated.GinPath("backups.task.retry"), handler.RetryTask)
	group.POST(generated.GinPath("backups.restore.cancel"), handler.CancelRestore)
	group.POST(generated.GinPath("backups.restore.retry"), handler.RetryRestore)
	group.POST(generated.GinPath("backups.restore.rollback"), handler.RollbackRestore)
	group.GET(generated.GinPath("backups.policies"), handler.Policies)
	group.POST(generated.GinPath("backups.policy.create"), handler.CreatePolicy)
	group.PATCH(generated.GinPath("backups.policy.update"), handler.UpdatePolicy)
	group.DELETE(generated.GinPath("backups.policy.delete"), handler.DeletePolicy)
	group.POST(generated.GinPath("backups.policy.enable"), handler.EnablePolicy)
	group.POST(generated.GinPath("backups.policy.disable"), handler.DisablePolicy)
	group.GET(generated.GinPath("backups.storage"), handler.Storage)
	group.GET(generated.GinPath("backups.offsite.targets"), handler.OffsiteTargets)
	group.POST(generated.GinPath("backups.offsite.target.save"), handler.SaveOffsiteTarget)
	group.POST(generated.GinPath("backups.offsite.target.test"), handler.TestOffsiteTarget)
	group.DELETE(generated.GinPath("backups.offsite.target.delete"), handler.DeleteOffsiteTarget)
	group.POST(generated.GinPath("backups.offsite.onedrive.login"), handler.StartOneDriveLogin)
	group.POST(generated.GinPath("backups.offsite.onedrive.poll"), handler.PollOneDriveLogin)
	group.GET(generated.GinPath("backups.offsite.copies"), handler.OffsiteCopies)
	group.POST(generated.GinPath("backups.offsite.copy"), handler.CopyArtifactOffsite)
	group.POST(generated.GinPath("backups.offsite.copy.retry"), handler.RetryOffsiteCopy)
	group.POST(generated.GinPath("backups.offsite.copy.fetch"), handler.FetchOffsiteCopy)
	group.GET(generated.GinPath("backups.offsite.panel.drills"), handler.PanelDrills)
	group.POST(generated.GinPath("backups.offsite.panel.drills.run"), handler.RunPanelDrill)
	group.POST(generated.GinPath("backups.offsite.panel.drills.settings"), handler.SavePanelDrillSettings)
	group.GET(generated.GinPath("backups.protection"), handler.Protection)
	group.POST(generated.GinPath("backups.drill"), handler.RunDrill)
	group.GET(generated.GinPath("backups.drills"), handler.Drills)
	group.GET(generated.GinPath("backups.coverage"), handler.Coverage)
	group.POST(generated.GinPath("backups.coverage.offsite"), handler.AddPolicyOffsite)
	group.POST(generated.GinPath("backups.migrate.plan"), handler.MigrationPlan)
	group.POST(generated.GinPath("backups.migrate.artifact"), handler.MigrateArtifact)
}

// Protection reports each policy's recovery point: when the last good backup
// was made, whether it is overdue for the schedule and how the last restore
// drill went. Sources are mapped the same way as the policy list.
func (h *BackupHandler) Protection(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	items, err := h.service.ProtectionForActor(c.Request.Context(), actor)
	if err != nil {
		writeBackupError(c, err)
		return
	}
	result := make([]gin.H, 0, len(items))
	for _, item := range items {
		entry := gin.H{"policyId": item.PolicyID, "name": item.Name, "source": mapBackupSource(item.Source), "schedule": item.Schedule, "enabled": item.Enabled, "intervalSeconds": item.IntervalSeconds, "state": item.State, "ageSeconds": item.AgeSeconds, "lastFailed": item.LastFailed, "verification": item.Verification, "lastArtifactId": item.LastArtifactID}
		if item.LastSuccessAt != nil {
			entry["lastSuccessAt"] = item.LastSuccessAt.UTC().Format(timeFormat)
		}
		if item.LastDrill != nil {
			entry["lastDrill"] = item.LastDrill
		}
		if item.LastRealRestore != nil {
			entry["lastRealRestore"] = item.LastRealRestore
		}
		result = append(result, entry)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "protection": result})
}

func (h *BackupHandler) RunDrill(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	drill, err := h.service.RunDrill(c.Request.Context(), actor, c.Param("policyId"), "manual")
	if err != nil {
		writeBackupError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "drill": drill})
}

func (h *BackupHandler) Drills(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	items, err := h.service.Drills(c.Request.Context(), actor, c.Query("policyId"))
	if err != nil {
		writeBackupError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "drills": items})
}

func (h *BackupHandler) Overview(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	items, err := h.service.ListArtifactsForActor(c.Request.Context(), actor, backupcenter.ArtifactFilter{Limit: 1000})
	if err != nil {
		writeBackupError(c, err)
		return
	}
	storage, err := h.service.ListStorageForActor(c.Request.Context(), actor)
	if err != nil {
		writeBackupError(c, err)
		return
	}
	counts := map[backupcenter.ArtifactState]int{}
	verificationPending := 0
	for _, item := range items {
		counts[item.State]++
		if item.Verification != backupcenter.VerificationVerified {
			verificationPending++
		}
	}
	payload := gin.H{"success": true, "artifactCount": len(items), "succeededCount": counts[backupcenter.ArtifactSucceeded], "failedCount": counts[backupcenter.ArtifactFailed], "pendingVerificationCount": verificationPending, "storage": mapBackupStorage(storage)}
	if forecast, err := h.service.ForecastForActor(c.Request.Context(), actor, storage); err == nil {
		payload["forecast"] = forecast
	}
	if h.service.Offsite != nil {
		payload["offsite"] = h.service.Offsite.Summary(c.Request.Context())
	}
	c.JSON(http.StatusOK, payload)
}

func (h *BackupHandler) Artifacts(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	items, err := h.service.ListArtifactsForActor(c.Request.Context(), actor, backupcenter.ArtifactFilter{HostID: c.Query("hostId"), Kind: backupcenter.SourceKind(c.Query("kind")), State: backupcenter.ArtifactState(c.Query("state")), Limit: queryLimit(c.Query("limit"))})
	if err != nil {
		writeBackupError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "artifacts": mapBackupArtifacts(items)})
}

func (h *BackupHandler) Artifact(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	item, err := h.service.GetArtifactForActor(c.Request.Context(), actor, c.Param("artifactId"))
	if err != nil {
		writeBackupError(c, err)
		return
	}
	job, err := h.backupJobForArtifact(c, item.ID)
	if err != nil {
		writeBackupError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "artifact": mapBackupArtifact(item), "backupJob": mapBackupJob(job), "verification": gin.H{"artifactId": item.ID, "state": item.Verification, "checksum": item.Checksum}, "task": mapBackupTask(taskcenter.Task{})})
}

func (h *BackupHandler) DownloadArtifact(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	file, item, err := h.service.OpenArtifact(c.Request.Context(), actor, c.Param("artifactId"))
	if err != nil {
		writeBackupError(c, err)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		writeBackupError(c, backupcenter.ErrNotFound)
		return
	}
	contentType, extension := "application/octet-stream", ".bin"
	if item.Format == "zip" {
		contentType, extension = "application/zip", ".zip"
	} else if item.Format == "sql" {
		contentType, extension = "application/sql", ".sql"
	} else if item.Format == "tar.gz" || item.Format == "tar.dedup" {
		contentType, extension = "application/gzip", ".tar.gz"
	}
	c.Header("Content-Type", contentType)
	c.Header("Content-Disposition", `attachment; filename="`+item.ID+extension+`"`)
	http.ServeContent(c.Writer, c.Request, item.ID+extension, info.ModTime(), file)
}

func (h *BackupHandler) CreateArtifact(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input generated.V8BackupCreateRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "备份参数无效"})
		return
	}
	item, task, err := h.service.CreateBackup(c.Request.Context(), actor, backupcenter.CreateRequest{Source: sourceFromInput(input.Source), PlanID: input.PlanId, PolicyID: input.PolicyId, StorageID: input.StorageId, Confirm: input.Confirm, IdempotencyKey: input.IdempotencyKey})
	if err != nil {
		writeBackupError(c, err)
		return
	}
	job, err := h.backupJobForArtifact(c, item.ID)
	if err != nil {
		writeBackupError(c, err)
		return
	}
	status := http.StatusCreated
	if task.ID != "" {
		status = http.StatusAccepted
	}
	c.JSON(status, gin.H{"success": true, "artifact": mapBackupArtifact(item), "backupJob": mapBackupJob(job), "task": mapBackupTask(task)})
}

func (h *BackupHandler) VerifyArtifact(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	item, verification, task, err := h.service.VerifyArtifactWithTask(c.Request.Context(), actor, c.Param("artifactId"))
	if err != nil {
		writeBackupError(c, err)
		return
	}
	job, err := h.backupJobForArtifact(c, item.ID)
	if err != nil {
		writeBackupError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "artifact": mapBackupArtifact(item), "backupJob": mapBackupJob(job), "verification": verification, "task": mapBackupTask(task)})
}

func (h *BackupHandler) DeleteArtifact(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input generated.V8BackupConfirmRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "删除确认参数无效"})
		return
	}
	if err := h.service.DeleteArtifact(c.Request.Context(), actor, c.Param("artifactId"), input.Confirm); err != nil {
		writeBackupError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *BackupHandler) Preflight(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input generated.V8BackupPreflightRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "预检参数无效"})
		return
	}
	status, checks, err := h.service.PreflightAs(c.Request.Context(), actor, backupcenter.PreflightRequest{Source: sourceFromInput(input.Source), StorageID: input.StorageId})
	if status == backupcenter.PreflightBlocked {
		c.JSON(http.StatusOK, gin.H{"success": false, "status": status, "checks": checks})
		return
	}
	if err != nil {
		writeBackupError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "status": status, "checks": checks})
}

func (h *BackupHandler) Plan(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input generated.V8BackupPlanRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "备份计划参数无效"})
		return
	}
	plan, err := h.service.PlanBackupAs(c.Request.Context(), actor, backupcenter.PreflightRequest{Source: sourceFromInput(input.Source), StorageID: input.StorageId})
	if err != nil {
		writeBackupError(c, err)
		return
	}
	if plan.Status == backupcenter.PreflightBlocked {
		c.JSON(http.StatusOK, gin.H{"success": false, "plan": mapBackupPlan(plan)})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "plan": mapBackupPlan(plan)})
}

func (h *BackupHandler) RestorePlan(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input generated.V8BackupRestorePlanRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "恢复计划参数无效"})
		return
	}
	plan, err := h.service.RestorePlanWithTarget(c.Request.Context(), actor, input.ArtifactId, input.TargetPath, input.TargetDatabase)
	if err != nil {
		writeBackupError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "plan": plan})
}

func (h *BackupHandler) ExecuteRestore(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input generated.V8BackupRestoreRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "恢复确认参数无效"})
		return
	}
	job, task, err := h.service.ExecuteRestore(c.Request.Context(), actor, c.Param("artifactId"), backupcenter.RestoreRequest{TargetPath: input.TargetPath, TargetDatabase: input.TargetDatabase, Confirm: input.Confirm, Force: input.Force, SafetyBackupReady: input.SafetyBackupReady, IdempotencyKey: input.IdempotencyKey})
	if err != nil {
		writeBackupError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"success": true, "restore": job, "task": mapBackupTask(task)})
}

func (h *BackupHandler) RestoreDetail(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	job, err := h.service.AuthorizeRestoreJob(c.Request.Context(), actor, c.Param("restoreJobId"))
	if err != nil {
		writeBackupError(c, err)
		return
	}
	var task taskcenter.Task
	if h.service.Tasks != nil && job.TaskID != "" {
		task, err = h.service.Tasks.Get(c.Request.Context(), actor.ID, actor.Role, job.TaskID)
		if err != nil {
			writeBackupError(c, err)
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "restore": mapBackupRestoreJob(job), "task": mapBackupTask(task)})
}

func (h *BackupHandler) CancelTask(c *gin.Context) { h.taskAction(c, false) }
func (h *BackupHandler) RetryTask(c *gin.Context)  { h.taskAction(c, true) }

func (h *BackupHandler) taskAction(c *gin.Context, retry bool) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h.service == nil || h.service.Tasks == nil {
		writeBackupError(c, backupcenter.ErrUnavailable)
		return
	}
	task, err := h.service.Tasks.Get(c.Request.Context(), actor.ID, actor.Role, c.Param("taskId"))
	if err == nil && task.Source != taskcenter.SourceBackup {
		err = taskcenter.ErrInvalidTask
	}
	if err != nil {
		writeBackupError(c, err)
		return
	}
	if task.HostID != "" && h.service.HostAccess != nil {
		if _, authErr := h.service.HostAccess.AuthorizeHost(actor, task.HostID); authErr != nil || hosts.RequireLevel(h.service.HostAccess, actor, task.HostID, hosts.LevelOperate) != nil {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
			return
		}
	}
	if retry {
		task, err = h.service.Tasks.Retry(c.Request.Context(), actor.ID, actor.Role, task.ID)
	} else {
		task, err = h.service.Tasks.Cancel(c.Request.Context(), actor.ID, actor.Role, task.ID)
	}
	if err != nil {
		writeBackupError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "task": mapBackupTask(task)})
}

func (h *BackupHandler) CancelRestore(c *gin.Context) { h.restoreTaskAction(c, false) }
func (h *BackupHandler) RetryRestore(c *gin.Context)  { h.restoreTaskAction(c, true) }

func (h *BackupHandler) restoreTaskAction(c *gin.Context, retry bool) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	job, err := h.service.AuthorizeRestoreJob(c.Request.Context(), actor, c.Param("restoreJobId"))
	if err != nil {
		writeBackupError(c, err)
		return
	}
	if h.service.Tasks == nil || job.TaskID == "" {
		writeBackupError(c, backupcenter.ErrUnavailable)
		return
	}
	var task taskcenter.Task
	if retry {
		task, err = h.service.Tasks.Retry(c.Request.Context(), actor.ID, actor.Role, job.TaskID)
	} else {
		task, err = h.service.Tasks.Cancel(c.Request.Context(), actor.ID, actor.Role, job.TaskID)
	}
	if err != nil {
		writeBackupError(c, err)
		return
	}
	if retry {
		source, decodeErr := taskcenter.DecodeBackupSource(task.SourceID)
		if decodeErr != nil || source.RestoreJobID == "" {
			writeBackupError(c, taskcenter.ErrInvalidTask)
			return
		}
		if retried, getErr := h.service.GetRestoreJob(c.Request.Context(), source.RestoreJobID); getErr != nil {
			writeBackupError(c, getErr)
			return
		} else {
			job = retried
		}
	} else {
		job, err = h.service.GetRestoreJob(c.Request.Context(), job.ID)
		if err != nil {
			writeBackupError(c, err)
			return
		}
	}
	c.JSON(http.StatusAccepted, gin.H{"success": true, "restore": mapBackupRestoreJob(job), "task": mapBackupTask(task)})
}

func (h *BackupHandler) RollbackRestore(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	job, task, err := h.service.RollbackRestore(c.Request.Context(), actor, c.Param("restoreJobId"))
	if err != nil {
		writeBackupError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"success": true, "restore": mapBackupRestoreJob(job), "task": mapBackupTask(task)})
}

func (h *BackupHandler) Policies(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	items, err := h.service.ListPoliciesForActor(c.Request.Context(), actor)
	if err != nil {
		writeBackupError(c, err)
		return
	}
	artifacts, err := h.service.ListArtifactsForActor(c.Request.Context(), actor, backupcenter.ArtifactFilter{Limit: 1000})
	if err != nil {
		writeBackupError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "policies": mapBackupPolicies(items, artifacts)})
}

func (h *BackupHandler) CreatePolicy(c *gin.Context) { h.savePolicy(c, "") }
func (h *BackupHandler) UpdatePolicy(c *gin.Context) { h.savePolicy(c, c.Param("policyId")) }
func (h *BackupHandler) savePolicy(c *gin.Context, id string) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input generated.V8BackupPolicy
	if err := c.ShouldBindBodyWith(&input, binding.JSON); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "备份策略参数无效"})
		return
	}
	source := sourceFromInput(input.Source)
	var createdAt time.Time
	if id != "" {
		input.ID = id
		current, err := h.service.GetPolicyForActor(c.Request.Context(), actor, id)
		if err != nil {
			writeBackupError(c, err)
			return
		}
		createdAt = current.CreatedAt
		// List responses intentionally omit execution metadata. A schedule-only
		// round trip must retain it on the server, not expose it or reconstruct
		// paths/credential references in the browser. Explicit source edits still
		// follow the existing full-source validation path.
		var raw struct {
			Source map[string]json.RawMessage `json:"source"`
		}
		body, _ := c.Get(gin.BodyBytesKey)
		if bytes, ok := body.([]byte); ok {
			_ = json.Unmarshal(bytes, &raw)
		}
		redacted := len(raw.Source) > 0
		for key := range raw.Source {
			switch strings.ToLower(key) {
			case "path", "credentialid", "includes", "excludes":
				redacted = false
			}
		}
		previous := current.Source
		if redacted && source.ID == previous.ID && source.Kind == previous.Kind && source.HostID == previous.HostID && source.Engine == previous.Engine && source.Port == previous.Port && source.Database == previous.Database && source.ApplicationInstanceID == previous.ApplicationInstanceID {
			name := source.Name
			source = previous
			source.Name = name
		}
	}
	item, err := h.service.SavePolicy(c.Request.Context(), actor, backupcenter.Policy{ID: input.ID, Name: input.Name, Source: source, StorageID: input.StorageId, Schedule: input.Schedule, Cron: input.Cron, RetentionCount: input.RetentionCount, MaxAgeDays: input.MaxAgeDays, Enabled: input.Enabled, CreatedAt: createdAt})
	if err != nil {
		writeBackupError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "policy": mapBackupPolicy(item, nil)})
}

func (h *BackupHandler) DeletePolicy(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input generated.V8BackupConfirmRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "策略删除确认参数无效"})
		return
	}
	if err := h.service.DeletePolicy(c.Request.Context(), actor, c.Param("policyId"), input.Confirm); err != nil {
		writeBackupError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
func (h *BackupHandler) EnablePolicy(c *gin.Context)  { h.togglePolicy(c, true) }
func (h *BackupHandler) DisablePolicy(c *gin.Context) { h.togglePolicy(c, false) }
func (h *BackupHandler) togglePolicy(c *gin.Context, enabled bool) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	item, err := h.service.GetPolicyForActor(c.Request.Context(), actor, c.Param("policyId"))
	if err == nil {
		item.Enabled = enabled
		item, err = h.service.SavePolicy(c.Request.Context(), actor, item)
	}
	if err != nil {
		writeBackupError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "policy": mapBackupPolicy(item, nil)})
}
func (h *BackupHandler) Storage(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	items, err := h.service.ListStorageForActor(c.Request.Context(), actor)
	if err != nil {
		writeBackupError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "storage": mapBackupStorage(items)})
}

func sourceFromInput(input generated.V8BackupSource) backupcenter.Source {
	return backupcenter.Source{ID: input.ID, Kind: backupcenter.SourceKind(input.Kind), HostID: input.HostID, Name: input.Name, Path: input.Path, Engine: input.Engine, Port: input.Port, Database: input.Database, CredentialID: input.CredentialId, ApplicationInstanceID: input.ApplicationInstanceId, Includes: input.Includes, Excludes: input.Excludes, Dedup: input.Dedup}
}
func mapBackupArtifact(item backupcenter.Artifact) gin.H {
	return gin.H{"id": item.ID, "name": item.Name, "source": mapBackupSource(item.Source), "hostId": item.HostID, "policyId": item.PolicyID, "storageId": item.StorageID, "format": item.Format, "size": item.Size, "checksum": item.Checksum, "createdAt": item.CreatedAt.UTC().Format(timeFormat), "expiresAt": optionalTime(item.ExpiresAt), "state": item.State, "verification": item.Verification, "manifestVersion": item.ManifestVersion, "metadata": item.Metadata, "locked": item.Locked}
}

func (h *BackupHandler) backupJobForArtifact(c *gin.Context, artifactID string) (backupcenter.BackupJob, error) {
	if h.service == nil || h.service.Repository == nil {
		return backupcenter.BackupJob{}, backupcenter.ErrUnavailable
	}
	items, err := h.service.Repository.ListBackupJobs(c.Request.Context())
	if err != nil {
		return backupcenter.BackupJob{}, err
	}
	for _, item := range items {
		if item.ArtifactID == artifactID {
			return item, nil
		}
	}
	return backupcenter.BackupJob{}, nil
}

func mapBackupJob(item backupcenter.BackupJob) gin.H {
	if item.ID == "" {
		return gin.H{}
	}
	return gin.H{"id": item.ID, "artifactId": item.ArtifactID, "taskId": item.TaskID, "planId": item.PlanID, "storageId": item.StorageID, "policyId": item.PolicyID, "source": mapBackupSource(item.Source), "state": item.State, "phase": item.Phase, "checkpoint": item.Checkpoint, "lastSuccessfulCheckpoint": item.LastSuccessfulCheckpoint, "progress": item.Progress, "cancellable": item.Cancellable, "retryable": item.Retryable, "attempt": item.Attempt, "retryOf": item.RetryOf, "failureCode": item.FailureCode, "failureStage": item.FailureStage, "failureCategory": item.FailureCategory, "safeMessage": item.SafeMessage, "error": item.Error, "cleanupWarning": item.CleanupWarning, "createdAt": item.CreatedAt.UTC().Format(timeFormat), "updatedAt": item.UpdatedAt.UTC().Format(timeFormat)}
}

func mapBackupRestoreJob(item backupcenter.RestoreJob) gin.H {
	return gin.H{"id": item.ID, "artifactId": item.ArtifactID, "safetyArtifactId": item.SafetyArtifactID, "taskId": item.TaskID, "rollbackTaskId": item.RollbackTaskID, "planId": item.PlanID, "targetPath": item.TargetPath, "targetDatabase": item.TargetDatabase, "preState": item.PreState, "state": item.State, "phase": item.Phase, "checkpoint": item.Checkpoint, "completedSteps": item.CompletedSteps, "currentStep": item.CurrentStep, "lastSuccessfulCheckpoint": item.LastSuccessfulCheckpoint, "progress": item.Progress, "cancellable": item.Cancellable, "retryable": item.Retryable, "rollbackAvailable": item.RollbackAvailable, "manualInterventionRequired": item.ManualInterventionRequired, "recoveryAction": item.RecoveryAction, "attempt": item.Attempt, "retryOf": item.RetryOf, "failureCode": item.FailureCode, "failureStage": item.FailureStage, "failureCategory": item.FailureCategory, "safeMessage": item.SafeMessage, "error": item.Error, "createdAt": item.CreatedAt.UTC().Format(timeFormat), "updatedAt": item.UpdatedAt.UTC().Format(timeFormat)}
}

func mapBackupArtifacts(items []backupcenter.Artifact) []gin.H {
	result := make([]gin.H, 0, len(items))
	for _, item := range items {
		result = append(result, mapBackupArtifact(item))
	}
	return result
}

func mapBackupPlan(item backupcenter.BackupPlan) gin.H {
	return gin.H{"id": item.ID, "source": mapBackupSource(item.Source), "storageId": item.StorageID, "status": item.Status, "checks": item.Checks, "steps": item.Steps, "warnings": item.Warnings, "requiresConfirm": item.RequiresConfirm, "canExecute": item.CanExecute, "cancellable": item.Cancellable, "createdAt": item.CreatedAt.UTC().Format(timeFormat)}
}
func mapBackupPolicy(item backupcenter.Policy, artifacts []backupcenter.Artifact) gin.H {
	result := gin.H{"id": item.ID, "name": item.Name, "source": mapBackupSource(item.Source), "storageId": item.StorageID, "schedule": item.Schedule, "cron": item.Cron, "retentionCount": item.RetentionCount, "maxAgeDays": item.MaxAgeDays, "enabled": item.Enabled, "createdAt": item.CreatedAt.UTC().Format(timeFormat), "updatedAt": item.UpdatedAt.UTC().Format(timeFormat), "lastRunAt": "", "nextRunAt": "", "lastResult": ""}
	for _, artifact := range artifacts {
		if artifact.PolicyID == item.ID {
			result["lastRunAt"] = artifact.CreatedAt.UTC().Format(timeFormat)
			result["lastResult"] = string(artifact.State)
			break
		}
	}
	if next := backupcenter.NextPolicyRun(item, time.Now().UTC()); next != nil {
		result["nextRunAt"] = next.Format(timeFormat)
	}
	return result
}
func mapBackupPolicies(items []backupcenter.Policy, artifacts []backupcenter.Artifact) []gin.H {
	result := make([]gin.H, 0, len(items))
	for _, item := range items {
		result = append(result, mapBackupPolicy(item, artifacts))
	}
	return result
}
func mapBackupStorage(items []backupcenter.Storage) []gin.H {
	result := make([]gin.H, 0, len(items))
	for _, item := range items {
		// Root is an internal filesystem path. Exposing it to every authenticated
		// user leaks server layout and can aid path targeting; operations use the
		// storage id and never require this value in the browser.
		result = append(result, gin.H{"id": item.ID, "name": item.Name, "kind": item.Kind, "usedBytes": item.UsedBytes, "dedupBytes": item.DedupBytes, "dedupLogicalBytes": item.DedupLogicalBytes, "freeBytes": item.FreeBytes, "artifactCount": item.ArtifactCount, "writable": item.Writable, "enabled": item.Enabled})
	}
	return result
}

// mapBackupSource deliberately returns a presentation DTO. Credential ids,
// source paths and include/exclude globs are execution metadata and must not be
// sent to a general authenticated browser response.
func mapBackupSource(item backupcenter.Source) gin.H {
	return gin.H{"id": item.ID, "kind": item.Kind, "hostId": item.HostID, "name": item.Name, "engine": item.Engine, "port": item.Port, "database": item.Database, "applicationInstanceId": item.ApplicationInstanceID, "dedup": item.Dedup}
}
func mapBackupTask(item taskcenter.Task) gin.H {
	if item.ID == "" {
		return gin.H{}
	}
	return gin.H{"id": item.ID, "source": item.Source, "sourceId": item.SourceID, "hostId": item.HostID, "name": item.Name, "status": item.Status, "progress": item.Progress, "attempt": item.Attempt, "retryOf": item.RetryOf, "cancelRequested": item.CancelRequested, "message": item.Message, "errorMessage": item.ErrorMessage, "createdAt": item.CreatedAt.UTC().Format(timeFormat), "updatedAt": item.UpdatedAt.UTC().Format(timeFormat)}
}
func optionalTime(value *time.Time) string {
	if value == nil || value.IsZero() {
		return ""
	}
	return value.Format(timeFormat)
}

const timeFormat = "2006-01-02T15:04:05.999999999Z07:00"

func queryLimit(value string) int {
	result, _ := strconv.Atoi(strings.TrimSpace(value))
	if result <= 0 || result > 1000 {
		return 100
	}
	return result
}

func writeBackupError(c *gin.Context, err error) {
	attachCause(c, err)
	status := http.StatusInternalServerError
	message := "备份服务不可用"
	switch {
	case errors.Is(err, backupcenter.ErrInvalid), errors.Is(err, backupcenter.ErrConfirmation):
		status = http.StatusBadRequest
		message = "备份请求无效或缺少确认"
	case errors.Is(err, backupcenter.ErrRestoreNotAllowed):
		status = http.StatusForbidden
		message = "当前用户没有该备份资源访问权限"
	case errors.Is(err, backupcenter.ErrUnsafePath), errors.Is(err, backupcenter.ErrConflict), errors.Is(err, backupcenter.ErrPreflightBlocked), errors.Is(err, backupcenter.ErrArtifactLocked):
		status = http.StatusConflict
		message = "备份操作被安全策略阻止"
	case errors.Is(err, backupcenter.ErrNotFound), errors.Is(err, taskcenter.ErrNotFound):
		status = http.StatusNotFound
		message = "备份资源不存在"

	case errors.Is(err, backupcenter.ErrChecksum):
		status = http.StatusUnprocessableEntity
		message = "备份完整性校验失败"
	case errors.Is(err, backupcenter.ErrUnsupported), errors.Is(err, backupcenter.ErrUnavailable):
		status = http.StatusServiceUnavailable
		message = "当前环境不支持该备份能力"
	case errors.Is(err, backupcenter.ErrNotCancellable), errors.Is(err, backupcenter.ErrRetryNotAllowed), errors.Is(err, taskcenter.ErrInvalidTransition), errors.Is(err, taskcenter.ErrNotCancellable):
		status = http.StatusConflict
		message = "当前任务状态不允许该操作"
	case errors.Is(err, taskcenter.ErrInvalidTask):
		status = http.StatusBadRequest
		message = "任务类型不匹配"
	}
	failure := backupcenter.ClassifyFailure(err)
	if failure.SafeMessage == "" {
		failure.SafeMessage = message
	}
	c.JSON(status, gin.H{
		"success":        false,
		"code":           failure.Code,
		"category":       failure.Category,
		"retryable":      failure.Retryable,
		"safeMessage":    failure.SafeMessage,
		"recoveryAction": failure.RecoveryAction,
		"message":        failure.SafeMessage,
	})
}
