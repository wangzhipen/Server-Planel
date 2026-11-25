package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/feature"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/logctx"
	"github.com/dapenginfo/server-panel-v4/internal/secnotice"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
	"github.com/dapenginfo/server-panel-v4/internal/sysmail"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/dapenginfo/server-panel-v4/internal/transfer"
	"github.com/gin-gonic/gin"
)

// WorkflowHandler is the typed V8 transport for durable tasks, transfers,
// audit, users and panel settings. It calls the domain services directly;
// there is deliberately no dispatch through the legacy HTTP mux.
type WorkflowHandler struct {
	tasks       *taskcenter.Service
	transfers   *transfer.Service
	coordinator *transfer.Coordinator
	auth        *auth.Service
	hosts       *hosts.AccessResolver
	audit       *audit.Service
	settings    *settings.Service
	// Notices mails owners about administrator changes to their accounts.
	Notices *secnotice.Notifier
	// RetentionShortened tells every administrator that a retention was
	// shortened (log audit LA5); what names it, from and to are days (0 is
	// "kept forever").
	RetentionShortened func(ctx context.Context, who server.Principal, what string, from, to int)
	// AuditHealth runs the full audit check (chains, seals, gaps) that
	// /audit/verify returns with the panel chain (LA5).
	AuditHealth func(ctx context.Context) (any, error)
}

// Shortened says a retention change removes records sooner (0 keeps them
// forever).
func Shortened(from, to int) bool { return to > 0 && (from <= 0 || to < from) }

func NewWorkflowHandler(tasks *taskcenter.Service, transfers *transfer.Service, coordinator *transfer.Coordinator, authService *auth.Service, hostAccess *hosts.AccessResolver, auditService *audit.Service, settingsService *settings.Service) *WorkflowHandler {
	return &WorkflowHandler{tasks: tasks, transfers: transfers, coordinator: coordinator, auth: authService, hosts: hostAccess, audit: auditService, settings: settingsService}
}

func RegisterWorkflowRoutes(group *gin.RouterGroup, handler *WorkflowHandler) {
	group.GET(generated.GinPath("tasks.list"), handler.ListTasks)
	group.GET("/tasks/summary", handler.TaskSummary)
	group.POST("/tasks/bulk", handler.BulkTaskAction)
	group.GET("/tasks/retention", handler.GetTaskRetention)
	group.POST("/tasks/retention/prune", handler.PruneTaskRetention)
	group.GET("/tasks/concurrency", handler.GetTaskConcurrency)
	group.PUT("/tasks/concurrency", handler.SaveTaskConcurrency)
	group.GET(generated.GinPath("tasks.detail"), handler.GetTask)
	group.GET(generated.GinPath("tasks.logs"), handler.GetTaskLogs)
	group.POST(generated.GinPath("tasks.cancel"), handler.CancelTask)
	group.POST(generated.GinPath("tasks.retry"), handler.RetryTask)
	group.POST("/tasks/:taskId/pause", handler.PauseTask)
	group.POST("/tasks/:taskId/resume", handler.ResumeTask)
	group.PATCH("/tasks/:taskId/schedule", handler.UpdateTaskSchedule)
	group.DELETE("/tasks/:taskId", handler.DeleteTask)
	group.GET(generated.GinPath("transfers.list"), handler.ListTransfers)
	group.POST(generated.GinPath("transfers.create"), handler.CreateTransfer)
	group.GET(generated.GinPath("transfers.detail"), handler.GetTransfer)
	group.POST(generated.GinPath("transfers.start"), handler.StartTransfer)
	group.POST(generated.GinPath("transfers.resume"), handler.ResumeTransfer)
	group.POST(generated.GinPath("transfers.cancel"), handler.CancelTransfer)
	group.GET(generated.GinPath("audit.list"), handler.ListAudit)
	group.GET(generated.GinPath("audit.retention"), handler.GetAuditRetention)
	group.POST(generated.GinPath("audit.retention.prune"), handler.PruneAuditRetention)
	group.GET(generated.GinPath("audit.verify"), handler.VerifyAudit)
	group.GET(generated.GinPath("users.list"), handler.ListUsers)
	group.POST(generated.GinPath("users.create"), handler.CreateUser)
	group.PUT(generated.GinPath("users.update"), handler.UpdateUser)
	group.PUT(generated.GinPath("users.password"), handler.ResetPassword)
	group.DELETE(generated.GinPath("users.delete"), handler.DeleteUser)
	group.GET(generated.GinPath("users.hosts"), handler.ListUserHosts)
	group.GET(generated.GinPath("users.access"), handler.UserAccess)
	group.POST(generated.GinPath("users.host.grant"), handler.GrantUserHost)
	group.DELETE(generated.GinPath("users.host.revoke"), handler.RevokeUserHost)
	group.GET(generated.GinPath("settings.panel"), handler.GetSettings)
	group.PUT(generated.GinPath("settings.panel.update"), handler.SaveSettings)
	group.GET(generated.GinPath("features.current"), handler.Features)
	group.GET(generated.GinPath("onboarding.status"), handler.GetOnboarding)
	group.PUT(generated.GinPath("onboarding.update"), handler.SaveOnboarding)
}

func (h *WorkflowHandler) actor(c *gin.Context) (server.Principal, hosts.User, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return server.Principal{}, hosts.User{}, false
	}
	return principal, hosts.User{ID: principal.ID, Role: principal.Role}, true
}

func parseTaskTimeFilter(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}
	}
	if days, ok := strings.CutSuffix(raw, "d"); ok {
		if n, err := strconv.Atoi(days); err == nil && n > 0 && n <= 3650 {
			return time.Now().UTC().Add(-time.Duration(n) * 24 * time.Hour)
		}
	} else if duration, err := time.ParseDuration(raw); err == nil && duration > 0 {
		return time.Now().UTC().Add(-duration)
	} else if at, err := time.Parse(time.RFC3339, raw); err == nil {
		return at.UTC()
	}
	return time.Time{}
}

func (h *WorkflowHandler) buildTaskFilter(c *gin.Context) taskcenter.Filter {
	activeRaw := strings.ToLower(strings.TrimSpace(c.Query("activeOnly")))
	return taskcenter.Filter{
		HostID:     strings.TrimSpace(c.Query("hostId")),
		Source:     taskcenter.Source(strings.TrimSpace(c.Query("source"))),
		Status:     taskcenter.Status(strings.TrimSpace(c.Query("status"))),
		Query:      strings.TrimSpace(c.Query("q")),
		Since:      parseTaskTimeFilter(c.Query("since")),
		Until:      parseTaskTimeFilter(c.Query("until")),
		ActiveOnly: activeRaw == "1" || activeRaw == "true",
		RetryOf:    strings.TrimSpace(c.Query("retryOf")),
		Limit:      queryInt(c.Query("limit"), 50),
		Offset:     queryInt(c.Query("offset"), 0),
	}
}

func (h *WorkflowHandler) ListTasks(c *gin.Context) {
	principal, actor, ok := h.actor(c)
	if !ok || h.tasks == nil {
		if h.tasks == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "task center unavailable"})
		}
		return
	}
	filter := h.buildTaskFilter(c)
	if filter.HostID != "" && !h.hostAllowed(actor, filter.HostID) {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
		return
	}
	items, total, err := h.tasks.List(c.Request.Context(), principal.ID, principal.Role, filter)
	if err != nil {
		h.taskError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "tasks": items, "total": total})
}

func (h *WorkflowHandler) TaskSummary(c *gin.Context) {
	principal, actor, ok := h.actor(c)
	if !ok || h.tasks == nil {
		if ok && h.tasks == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "task center unavailable"})
		}
		return
	}
	filter := h.buildTaskFilter(c)
	if filter.HostID != "" && !h.hostAllowed(actor, filter.HostID) {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
		return
	}
	summary, err := h.tasks.Summary(c.Request.Context(), principal.ID, principal.Role, filter)
	if err != nil {
		h.taskError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "summary": summary})
}

func (h *WorkflowHandler) GetTask(c *gin.Context) {
	principal, actor, ok := h.actor(c)
	if !ok || h.tasks == nil {
		if ok && h.tasks == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "task center unavailable"})
		}
		return
	}
	item, err := h.tasks.Get(c.Request.Context(), principal.ID, principal.Role, c.Param("taskId"))
	if err != nil {
		h.taskError(c, err)
		return
	}
	if item.HostID != "" && !h.taskHostReadable(actor, item.HostID) {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
		return
	}
	// Stages are part of the durable task projection. Older in-memory stores
	// used by lightweight tests may not implement the optional stage store; in
	// that case return an explicit empty list rather than manufacturing stage
	// progress or failing an otherwise readable task.
	stages := []taskcenter.Stage{}
	if h.tasks != nil {
		if projected, stageErr := h.tasks.Stages(c.Request.Context(), principal.ID, principal.Role, item.ID); stageErr == nil {
			stages = projected
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "task": item, "stages": stages})
}

func (h *WorkflowHandler) GetTaskLogs(c *gin.Context) {
	principal, actor, ok := h.actor(c)
	if !ok || h.tasks == nil {
		if ok && h.tasks == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "task center unavailable"})
		}
		return
	}
	item, err := h.tasks.Get(c.Request.Context(), principal.ID, principal.Role, c.Param("taskId"))
	if err != nil {
		h.taskError(c, err)
		return
	}
	if item.HostID != "" && !h.taskHostReadable(actor, item.HostID) {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
		return
	}
	logs, err := h.tasks.Logs(c.Request.Context(), principal.ID, principal.Role, c.Param("taskId"), queryInt(c.Query("after"), 0), queryInt(c.Query("limit"), 200))
	if err != nil {
		h.taskError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "logs": logs})
}

func (h *WorkflowHandler) CancelTask(c *gin.Context) { h.taskAction(c, "cancel") }
func (h *WorkflowHandler) RetryTask(c *gin.Context)  { h.taskAction(c, "retry") }
func (h *WorkflowHandler) PauseTask(c *gin.Context)  { h.taskAction(c, "pause") }
func (h *WorkflowHandler) ResumeTask(c *gin.Context) { h.taskAction(c, "resume") }

func (h *WorkflowHandler) taskAction(c *gin.Context, action string) {
	principal, actor, ok := h.actor(c)
	if !ok || h.tasks == nil {
		if ok && h.tasks == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "task center unavailable"})
		}
		return
	}
	id := c.Param("taskId")
	item, err := h.tasks.Get(c.Request.Context(), principal.ID, principal.Role, id)
	if err != nil {
		h.taskError(c, err)
		return
	}
	if item.HostID != "" {
		if !h.hostAllowed(actor, item.HostID) || hosts.RequireLevel(h.hosts, actor, item.HostID, hosts.LevelOperate) != nil {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
			return
		}
	}
	var updated taskcenter.Task
	switch action {
	case "retry":
		updated, err = h.tasks.Retry(c.Request.Context(), principal.ID, principal.Role, id)
	case "pause":
		updated, err = h.tasks.Pause(c.Request.Context(), principal.ID, principal.Role, id)
	case "resume":
		updated, err = h.tasks.Resume(c.Request.Context(), principal.ID, principal.Role, id)
	default:
		updated, err = h.tasks.Cancel(c.Request.Context(), principal.ID, principal.Role, id)
	}
	if err != nil {
		h.taskError(c, err)
		return
	}
	h.record(c, principal, "task."+action, updated.HostID, updated.ID, "success")
	c.JSON(http.StatusOK, gin.H{"success": true, "task": updated})
}

func (h *WorkflowHandler) DeleteTask(c *gin.Context) {
	principal, actor, ok := h.actor(c)
	if !ok || h.tasks == nil {
		if ok && h.tasks == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "task center unavailable"})
		}
		return
	}
	id := c.Param("taskId")
	item, err := h.tasks.Get(c.Request.Context(), principal.ID, principal.Role, id)
	if err != nil {
		h.taskError(c, err)
		return
	}
	if item.HostID != "" {
		if !h.hostAllowed(actor, item.HostID) || hosts.RequireLevel(h.hosts, actor, item.HostID, hosts.LevelOperate) != nil {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
			return
		}
	}
	if err := h.tasks.Delete(c.Request.Context(), principal.ID, principal.Role, id); err != nil {
		h.taskError(c, err)
		return
	}
	h.record(c, principal, "task.delete", item.HostID, item.ID, "success")
	c.JSON(http.StatusOK, gin.H{"success": true, "deleted": id})
}

func (h *WorkflowHandler) BulkTaskAction(c *gin.Context) {
	principal, actor, ok := h.actor(c)
	if !ok || h.tasks == nil {
		if ok && h.tasks == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "task center unavailable"})
		}
		return
	}
	var input struct {
		Action string   `json:"action"`
		IDs    []string `json:"ids"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || len(input.IDs) == 0 || len(input.IDs) > 100 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid bulk task request"})
		return
	}
	if input.Action != "cancel" && input.Action != "retry" && input.Action != "delete" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "unsupported bulk task action"})
		return
	}
	type bulkFailure struct {
		ID    string `json:"id"`
		Error string `json:"error"`
	}
	succeeded := []string{}
	failed := []bulkFailure{}
	seen := map[string]struct{}{}
	for _, rawID := range input.IDs {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		item, err := h.tasks.Get(c.Request.Context(), principal.ID, principal.Role, id)
		if err != nil {
			failed = append(failed, bulkFailure{ID: id, Error: err.Error()})
			continue
		}
		if item.HostID != "" && (!h.hostAllowed(actor, item.HostID) || hosts.RequireLevel(h.hosts, actor, item.HostID, hosts.LevelOperate) != nil) {
			failed = append(failed, bulkFailure{ID: id, Error: "host access denied"})
			continue
		}
		var actionErr error
		switch input.Action {
		case "cancel":
			_, actionErr = h.tasks.Cancel(c.Request.Context(), principal.ID, principal.Role, id)
		case "retry":
			_, actionErr = h.tasks.Retry(c.Request.Context(), principal.ID, principal.Role, id)
		case "delete":
			actionErr = h.tasks.Delete(c.Request.Context(), principal.ID, principal.Role, id)
		}
		if actionErr != nil {
			failed = append(failed, bulkFailure{ID: id, Error: actionErr.Error()})
			continue
		}
		succeeded = append(succeeded, id)
	}
	h.record(c, principal, "task.bulk", "", input.Action+":"+strconv.Itoa(len(succeeded)), "success")
	c.JSON(http.StatusOK, gin.H{"success": true, "action": input.Action, "succeeded": succeeded, "failed": failed})
}

func (h *WorkflowHandler) GetTaskRetention(c *gin.Context) {
	_, actor, ok := h.actor(c)
	if !ok || actor.Role != "admin" || h.tasks == nil {
		if ok && actor.Role != "admin" {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		} else if ok {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "task center unavailable"})
		}
		return
	}
	keepDays := queryInt(c.Query("keepDays"), 30)
	if keepDays < 1 || keepDays > 3650 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "keepDays must be between 1 and 3650"})
		return
	}
	report, err := h.tasks.Prune(c.Request.Context(), taskcenter.RetentionPolicy{
		KeepFor:   time.Duration(keepDays) * 24 * time.Hour,
		BatchSize: 500,
		DryRun:    true,
	})
	if err != nil {
		h.taskError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "keepDays": keepDays, "report": report})
}

func (h *WorkflowHandler) PruneTaskRetention(c *gin.Context) {
	principal, actor, ok := h.actor(c)
	if !ok || actor.Role != "admin" || h.tasks == nil {
		if ok && actor.Role != "admin" {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		} else if ok {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "task center unavailable"})
		}
		return
	}
	var input struct {
		KeepDays  int  `json:"keepDays"`
		BatchSize int  `json:"batchSize"`
		DryRun    bool `json:"dryRun"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid retention request"})
		return
	}
	if input.KeepDays < 1 || input.KeepDays > 3650 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "keepDays must be between 1 and 3650"})
		return
	}
	if input.BatchSize <= 0 || input.BatchSize > 1000 {
		input.BatchSize = 500
	}
	report, err := h.tasks.Prune(c.Request.Context(), taskcenter.RetentionPolicy{
		KeepFor:   time.Duration(input.KeepDays) * 24 * time.Hour,
		BatchSize: input.BatchSize,
		DryRun:    input.DryRun,
	})
	if err != nil {
		h.taskError(c, err)
		return
	}
	if !input.DryRun {
		h.record(c, principal, "task.retention.prune", "", strconv.Itoa(report.Deleted), "success")
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "keepDays": input.KeepDays, "dryRun": input.DryRun, "report": report})
}

func (h *WorkflowHandler) GetTaskConcurrency(c *gin.Context) {
	_, _, ok := h.actor(c)
	if !ok || h.tasks == nil {
		if ok && h.tasks == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "task center unavailable"})
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "concurrency": h.tasks.GetConcurrencyStats()})
}

func (h *WorkflowHandler) SaveTaskConcurrency(c *gin.Context) {
	principal, actor, ok := h.actor(c)
	if !ok || actor.Role != "admin" || h.tasks == nil {
		if ok && actor.Role != "admin" {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		} else if ok {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "task center unavailable"})
		}
		return
	}
	var input taskcenter.ConcurrencyPolicy
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid concurrency policy"})
		return
	}
	saved := h.tasks.SetConcurrencyPolicy(input)
	h.record(c, principal, "task.concurrency.update", "", strconv.Itoa(saved.MaxGlobal)+"/"+strconv.Itoa(saved.MaxPerHost), "success")
	c.JSON(http.StatusOK, gin.H{"success": true, "concurrency": h.tasks.GetConcurrencyStats()})
}

func (h *WorkflowHandler) UpdateTaskSchedule(c *gin.Context) {
	principal, actor, ok := h.actor(c)
	if !ok || h.tasks == nil {
		if ok && h.tasks == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "task center unavailable"})
		}
		return
	}
	id := c.Param("taskId")
	item, err := h.tasks.Get(c.Request.Context(), principal.ID, principal.Role, id)
	if err != nil {
		h.taskError(c, err)
		return
	}
	if item.HostID != "" {
		if !h.hostAllowed(actor, item.HostID) || hosts.RequireLevel(h.hosts, actor, item.HostID, hosts.LevelOperate) != nil {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
			return
		}
	}
	var input struct {
		Priority       *int    `json:"priority"`
		RunAfter       *string `json:"runAfter"`
		DependsOn      *string `json:"dependsOn"`
		TimeoutSeconds *int    `json:"timeoutSeconds"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid task schedule request"})
		return
	}
	patch := taskcenter.ScheduleUpdate{
		Priority:       input.Priority,
		DependsOn:      input.DependsOn,
		TimeoutSeconds: input.TimeoutSeconds,
	}
	if input.RunAfter != nil {
		raw := strings.TrimSpace(*input.RunAfter)
		if raw == "" {
			zero := time.Time{}
			patch.RunAfter = &zero
		} else if parsed, parseErr := time.Parse(time.RFC3339, raw); parseErr == nil {
			utc := parsed.UTC()
			patch.RunAfter = &utc
		} else {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid runAfter timestamp"})
			return
		}
	}
	updated, err := h.tasks.UpdateSchedule(c.Request.Context(), principal.ID, principal.Role, id, patch)
	if err != nil {
		h.taskError(c, err)
		return
	}
	h.record(c, principal, "task.schedule.update", updated.HostID, updated.ID, "success")
	c.JSON(http.StatusOK, gin.H{"success": true, "task": updated})
}

func (h *WorkflowHandler) ListTransfers(c *gin.Context) {
	principal, _, ok := h.actor(c)
	if !ok || h.transfers == nil {
		return
	}
	items, err := h.transfers.List(c.Request.Context(), principal.ID, transfer.Status(strings.TrimSpace(c.Query("status"))))
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "transfer list unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "tasks": items})
}

func (h *WorkflowHandler) CreateTransfer(c *gin.Context) {
	principal, actor, ok := h.actor(c)
	if !ok || h.transfers == nil {
		return
	}
	var input generated.V8TransferInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid transfer request"})
		return
	}
	task := transfer.Task{UserID: principal.ID, SourceType: input.SourceType, SourceHostID: input.SourceHostId, SourcePath: input.SourcePath, DestinationType: input.DestinationType, DestinationHostID: input.DestinationHostId, DestinationPath: input.DestinationPath, Checksum: input.Checksum}
	task.Size = int64(input.Size)
	if !h.transferAllowed(actor, task) {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
		return
	}
	created, err := h.transfers.Create(c.Request.Context(), task)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "transfer could not be created"})
		return
	}
	h.record(c, principal, "transfer.create", created.SourceHostID, created.ID, "success")
	c.JSON(http.StatusCreated, gin.H{"success": true, "task": created})
}

func (h *WorkflowHandler) transferAction(c *gin.Context, action string) {
	principal, actor, ok := h.actor(c)
	if !ok || h.transfers == nil {
		return
	}
	id := c.Param("transferId")
	item, err := h.transfers.Get(c.Request.Context(), id)
	if err != nil || item.UserID != principal.ID {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "transfer not found"})
		return
	}
	if action != "cancel" && !h.transferAllowed(actor, item) {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
		return
	}
	var updated transfer.Task
	switch action {
	case "start":
		updated, err = h.transfers.Start(id)
	case "resume":
		updated, err = h.transfers.Resume(id)
	case "cancel":
		updated, err = h.transfers.Cancel(id)
		// Stop the relay too (B4-10): marking the record alone let the copy
		// run on for seconds and finish under a "cancelled" task.
		if err == nil && h.coordinator != nil {
			h.coordinator.Cancel(id)
		}
	}
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "transfer state does not allow this operation"})
		return
	}
	if action != "cancel" && h.coordinator != nil {
		go func() {
			if runErr := h.coordinator.Run(context.Background(), actor, id); runErr != nil {
				log.Printf("transfer %s: %s stopped: %v", id, action, runErr)
			}
		}()
	}
	h.record(c, principal, "transfer."+action, updated.SourceHostID, updated.ID, "success")
	c.JSON(http.StatusOK, gin.H{"success": true, "task": updated})
}

func (h *WorkflowHandler) GetTransfer(c *gin.Context) {
	principal, actor, ok := h.actor(c)
	if !ok || h.transfers == nil {
		return
	}
	item, err := h.transfers.Get(c.Request.Context(), c.Param("transferId"))
	if err != nil || item.UserID != principal.ID {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "transfer not found"})
		return
	}
	if (item.SourceHostID != "" && !h.hostAllowed(actor, item.SourceHostID)) || (item.DestinationHostID != "" && !h.hostAllowed(actor, item.DestinationHostID)) {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "task": item})
}
func (h *WorkflowHandler) StartTransfer(c *gin.Context)  { h.transferAction(c, "start") }
func (h *WorkflowHandler) ResumeTransfer(c *gin.Context) { h.transferAction(c, "resume") }
func (h *WorkflowHandler) CancelTransfer(c *gin.Context) { h.transferAction(c, "cancel") }

func (h *WorkflowHandler) ListAudit(c *gin.Context) {
	principal, _, ok := h.actor(c)
	if !ok || h.audit == nil {
		if h.audit == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "audit unavailable"})
		}
		return
	}
	filter := audit.Filter{HostID: c.Query("hostId"), Action: c.Query("action"), Outcome: c.Query("outcome"), ExcludeAction: c.Query("excludeAction"), Category: c.Query("category"), Query: c.Query("q"), IncludeSystem: c.Query("system") == "1", Sensitive: c.Query("sensitive") == "1", Limit: queryInt(c.Query("limit"), 100), Offset: queryInt(c.Query("offset"), 0)}
	if !hosts.SeesAudit(principal.Role) {
		filter.UserID = principal.ID
	} else if user := strings.TrimSpace(c.Query("userId")); user != "" {
		filter.UserID = user
	}
	// since is a duration back from now ("24h", "7d") or an RFC 3339 time.
	if since := strings.TrimSpace(c.Query("since")); since != "" {
		if days, ok := strings.CutSuffix(since, "d"); ok {
			if n, err := strconv.Atoi(days); err == nil && n > 0 && n <= 3650 {
				filter.Since = time.Now().Add(-time.Duration(n) * 24 * time.Hour)
			}
		} else if duration, err := time.ParseDuration(since); err == nil && duration > 0 {
			filter.Since = time.Now().Add(-duration)
		} else if at, err := time.Parse(time.RFC3339, since); err == nil {
			filter.Since = at
		}
	}
	items, err := h.audit.List(c.Request.Context(), filter)
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "audit unavailable"})
		return
	}
	recordView(c, h.audit, "panel-audit")
	response := gin.H{"success": true, "events": items, "hasMore": len(items) == filter.Limit}
	if c.Query("summary") == "1" {
		if summary, summaryErr := h.audit.Summary(c.Request.Context(), filter); summaryErr == nil {
			response["summary"] = summary
		}
	}
	c.JSON(http.StatusOK, response)
}

func (h *WorkflowHandler) GetAuditRetention(c *gin.Context) {
	_, actor, ok := h.actor(c)
	if !ok || actor.Role != "admin" || h.audit == nil || h.settings == nil {
		if ok && actor.Role != "admin" {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		} else {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "audit retention unavailable"})
		}
		return
	}
	value, err := h.settings.Panel(c.Request.Context())
	if err != nil {
		h.settingsError(c, err)
		return
	}
	if value.AuditHistoryRetentionDays <= 0 {
		c.JSON(http.StatusOK, retentionResponse(false, audit.RetentionReport{}, value.AuditHistoryRetentionDays, h.audit.RetentionStatus()))
		return
	}
	report, err := h.audit.Prune(c.Request.Context(), time.Duration(value.AuditHistoryRetentionDays)*24*time.Hour, 500, true)
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "audit retention unavailable"})
		return
	}
	c.JSON(http.StatusOK, retentionResponse(true, report, value.AuditHistoryRetentionDays, h.audit.RetentionStatus()))
}

func (h *WorkflowHandler) PruneAuditRetention(c *gin.Context) {
	principal, actor, ok := h.actor(c)
	if !ok || actor.Role != "admin" || h.audit == nil || h.settings == nil {
		if ok && actor.Role != "admin" {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		} else {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "audit retention unavailable"})
		}
		return
	}
	var input generated.V8AuditRetentionRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid retention request"})
		return
	}
	value, err := h.settings.Panel(c.Request.Context())
	if err != nil {
		h.settingsError(c, err)
		return
	}
	if value.AuditHistoryRetentionDays <= 0 {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "audit retention is disabled"})
		return
	}
	report, err := h.audit.Prune(c.Request.Context(), time.Duration(value.AuditHistoryRetentionDays)*24*time.Hour, input.BatchSize, input.DryRun)
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "audit retention failed"})
		return
	}
	h.record(c, principal, "audit.retention.prune", "", strconv.Itoa(report.Deleted), "success")
	c.JSON(http.StatusOK, retentionResponse(true, report, value.AuditHistoryRetentionDays, h.audit.RetentionStatus()))
}

// VerifyAudit checks the audit hash chain. A broken chain is itself audited.
func (h *WorkflowHandler) VerifyAudit(c *gin.Context) {
	principal, actor, ok := h.actor(c)
	if !ok {
		return
	}
	if !hosts.SeesAudit(actor.Role) {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return
	}
	if h.audit == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "audit log unavailable"})
		return
	}
	result, err := h.audit.Verify(c.Request.Context())
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "audit verification failed"})
		return
	}
	if !result.Intact {
		h.record(c, principal, "audit.verify", "", strconv.FormatInt(result.BrokenAt, 10), "failed")
	}
	response := gin.H{"success": true, "intact": result.Intact, "checked": result.Checked, "firstSeq": result.FirstSeq, "lastSeq": result.LastSeq, "unchained": result.Unchained, "brokenAt": result.BrokenAt, "brokenId": result.BrokenID, "reason": result.Reason, "checkedAt": result.CheckedAt.Format(time.RFC3339)}
	if h.AuditHealth != nil {
		if health, err := h.AuditHealth(c.Request.Context()); err == nil {
			response["health"] = health
		}
	}
	c.JSON(http.StatusOK, response)
}

func retentionResponse(success bool, report audit.RetentionReport, retentionDays int, status audit.RetentionStatus) gin.H {
	response := gin.H{
		"success": success, "cutoff": report.Cutoff.UTC().Format(time.RFC3339Nano), "candidates": report.Candidates,
		"deleted": report.Deleted, "retentionDays": retentionDays, "lastCandidates": status.Candidates, "lastDeleted": status.Deleted,
	}
	if report.Oldest != nil {
		response["oldestRecord"] = report.Oldest.UTC().Format(time.RFC3339Nano)
	}
	if !status.LastRunAt.IsZero() {
		response["lastRunAt"] = status.LastRunAt.UTC().Format(time.RFC3339Nano)
	}
	if status.LastError != "" {
		response["lastError"] = "retention run failed"
	}
	return response
}

func (h *WorkflowHandler) ListUsers(c *gin.Context) {
	if h.auth == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "user management unavailable"})
		return
	}
	items, err := h.auth.ListUsers(c.Request.Context())
	if err != nil {
		h.userError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "users": items})
}
func (h *WorkflowHandler) CreateUser(c *gin.Context) {
	principal, _, ok := h.actor(c)
	if !ok || h.auth == nil {
		return
	}
	var input generated.V8UserInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid user request"})
		return
	}
	profile := auth.UserProfileUpdate{}
	for target, value := range map[**string]string{&profile.DisplayName: input.DisplayName, &profile.Email: input.Email, &profile.Note: input.Note} {
		if value = strings.TrimSpace(value); value != "" {
			copied := value
			*target = &copied
		}
	}
	item, err := h.auth.CreateUserWith(c.Request.Context(), strings.TrimSpace(input.Username), input.Password, input.Role, input.MustChangePassword, profile)
	if err != nil {
		h.userError(c, err)
		return
	}
	h.record(c, principal, "user.create", "", item.ID, "success")
	c.JSON(http.StatusCreated, gin.H{"success": true, "user": item})
}
func (h *WorkflowHandler) UpdateUser(c *gin.Context) {
	principal, _, ok := h.actor(c)
	if !ok || h.auth == nil {
		return
	}
	var input generated.V8UserUpdate
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid user request"})
		return
	}
	before, _ := managedUser(c.Request.Context(), h.auth, c.Param("userId"))
	item, err := h.auth.UpdateUser(c.Request.Context(), c.Param("userId"), input.Role, input.Status)
	if err != nil {
		h.userError(c, err)
		return
	}
	h.record(c, principal, "user.update", "", item.ID, "success")
	notifyAccountChange(c.Request.Context(), h.Notices, before, item, principal.Username)
	c.JSON(http.StatusOK, gin.H{"success": true, "user": item})
}
func (h *WorkflowHandler) ResetPassword(c *gin.Context) {
	principal, _, ok := h.actor(c)
	if !ok || h.auth == nil {
		return
	}
	var input generated.V8PasswordInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid password request"})
		return
	}
	if err := h.auth.AdminSetPassword(c.Request.Context(), c.Param("userId"), input.Password, input.MustChangePassword); err != nil {
		h.userError(c, err)
		return
	}
	h.record(c, principal, "user.password.change", "", c.Param("userId"), "success")
	if c.Param("userId") != principal.ID {
		h.Notices.Notify(c.Request.Context(), c.Param("userId"), "", sysmail.EventPasswordSet, "", principal.Username)
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
func (h *WorkflowHandler) DeleteUser(c *gin.Context) {
	principal, _, ok := h.actor(c)
	if !ok || h.auth == nil {
		return
	}
	if err := h.auth.SoftDeleteUser(c.Request.Context(), c.Param("userId")); err != nil {
		h.userError(c, err)
		return
	}
	h.record(c, principal, "user.delete", "", c.Param("userId"), "success")
	c.JSON(http.StatusOK, gin.H{"success": true})
}
func (h *WorkflowHandler) ListUserHosts(c *gin.Context) {
	if h.auth == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "user management unavailable"})
		return
	}
	grants, err := h.auth.HostGrants(c.Request.Context(), c.Param("userId"))
	if err != nil {
		h.userError(c, err)
		return
	}
	ids := make([]string, 0, len(grants))
	for _, grant := range grants {
		ids = append(ids, grant.HostID)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "hostIds": ids, "grants": grants})
}

// UserAccess shows what a user can do on every host: the effective level
// (role cap and grants combined) and where it comes from.
func (h *WorkflowHandler) UserAccess(c *gin.Context) {
	principal, _, ok := h.actor(c)
	if !ok || h.auth == nil || h.hosts == nil {
		if ok {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "user management unavailable"})
		}
		return
	}
	ctx := c.Request.Context()
	targetID := c.Param("userId")
	var user auth.User
	if found, err := h.auth.User(ctx, targetID); err == nil {
		user = found
	} else if users, listErr := h.auth.ListUsers(ctx); listErr == nil {
		for _, item := range users {
			if item.ID == targetID {
				user = auth.User{ID: item.ID, Username: item.Username, Role: item.Role, Enabled: item.Status == "active"}
				break
			}
		}
	}
	if user.ID == "" {
		h.userError(c, auth.ErrUserNotFound)
		return
	}
	direct, _ := h.auth.HostGrants(ctx, user.ID)
	byHost := map[string]auth.HostGrant{}
	for _, grant := range direct {
		byHost[grant.HostID] = grant
	}
	all, err := h.hosts.ManagedHosts(hosts.User{ID: principal.ID, Role: principal.Role})
	if err != nil {
		h.userError(c, err)
		return
	}
	target := hosts.User{ID: user.ID, Role: user.Role}
	rows := make([]gin.H, 0, len(all))
	for _, host := range all {
		level, _ := h.hosts.HostLevel(target, host.ID)
		row := gin.H{"hostId": host.ID, "name": host.Name, "address": host.Address, "enabled": host.Enabled, "level": level.String()}
		grant, hasDirect := byHost[host.ID]
		if hasDirect {
			row["direct"] = grant
		}
		directLevel := hosts.LevelNone
		if hasDirect && !grant.Expired {
			directLevel = hosts.ParseLevel(grant.Level)
		}
		switch {
		case user.Role == auth.RoleAdmin:
			row["source"] = "admin"
		case user.Role == auth.RoleAuditor:
			row["source"] = "auditor"
		case level == hosts.LevelNone:
			row["source"] = "none"
		case directLevel >= level:
			row["source"] = "direct"
		default:
			row["source"] = "group"
		}
		rows = append(rows, row)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "user": gin.H{"id": user.ID, "username": user.Username, "role": user.Role, "enabled": user.Enabled, "roleCap": hosts.RoleCap(user.Role).String()}, "hosts": rows})
}
func (h *WorkflowHandler) GrantUserHost(c *gin.Context) {
	principal, _, ok := h.actor(c)
	if !ok || h.auth == nil {
		return
	}
	var input generated.V8HostGrant
	if err := c.ShouldBindJSON(&input); err != nil || strings.TrimSpace(input.HostID) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "hostId required"})
		return
	}
	grant, err := h.auth.SetHostGrant(c.Request.Context(), c.Param("userId"), input.HostID, input.Level, input.ExpiresAt)
	if err != nil {
		h.userError(c, err)
		return
	}
	target := c.Param("userId") + " level=" + grant.Level
	if grant.ExpiresAt != "" {
		target += " until " + grant.ExpiresAt
	}
	h.record(c, principal, "user.host.grant", input.HostID, target, "success")
	c.JSON(http.StatusOK, gin.H{"success": true, "grant": grant})
}
func (h *WorkflowHandler) RevokeUserHost(c *gin.Context) {
	principal, _, ok := h.actor(c)
	if !ok || h.auth == nil {
		return
	}
	if err := h.auth.RevokeHost(c.Request.Context(), c.Param("userId"), c.Param("hostId")); err != nil {
		h.userError(c, err)
		return
	}
	h.record(c, principal, "user.host.remove", c.Param("hostId"), c.Param("userId"), "success")
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *WorkflowHandler) GetSettings(c *gin.Context) {
	if h.settings == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "settings unavailable"})
		return
	}
	value, err := h.settings.Panel(c.Request.Context())
	if err != nil {
		h.settingsError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": value})
}
func (h *WorkflowHandler) SaveSettings(c *gin.Context) {
	if h.settings == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "settings unavailable"})
		return
	}
	var value settings.Panel
	if err := c.ShouldBindJSON(&value); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid settings"})
		return
	}
	principal, hasPrincipal := server.CurrentPrincipal(c)
	previous, previousErr := h.settings.Panel(c.Request.Context())
	saved, err := h.settings.SavePanel(c.Request.Context(), value)
	if err != nil {
		h.settingsError(c, err)
		return
	}
	if hasPrincipal && previousErr == nil && previous.AuditHistoryRetentionDays != saved.AuditHistoryRetentionDays {
		h.record(c, principal, "settings.audit-retention.update", "", strconv.Itoa(saved.AuditHistoryRetentionDays), "success")
		if Shortened(previous.AuditHistoryRetentionDays, saved.AuditHistoryRetentionDays) {
			h.record(c, principal, "audit.retention.shorten", "panel-audit", strconv.Itoa(previous.AuditHistoryRetentionDays)+" -> "+strconv.Itoa(saved.AuditHistoryRetentionDays)+" days", "success")
			if h.RetentionShortened != nil {
				h.RetentionShortened(c.Request.Context(), principal, "panel-audit", previous.AuditHistoryRetentionDays, saved.AuditHistoryRetentionDays)
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": saved})
}

func (h *WorkflowHandler) Features(c *gin.Context) {
	principal, _, ok := h.actor(c)
	if !ok {
		return
	}
	manifest := feature.Manifest()
	if principal.Role != "admin" {
		for name, item := range manifest {
			if item.Permission == "admin" {
				item.Enabled = false
				manifest[name] = item
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "features": manifest})
}

func (h *WorkflowHandler) hostAllowed(actor hosts.User, hostID string) bool {
	return h.hosts != nil && func() bool { _, err := h.hosts.AuthorizeHost(actor, hostID); return err == nil }()
}

func (h *WorkflowHandler) transferAllowed(actor hosts.User, task transfer.Task) bool {
	if h.hosts == nil {
		return false
	}
	if task.SourceHostID != "" {
		if _, err := h.hosts.AuthorizeLevel(actor, task.SourceHostID, hosts.LevelView); err != nil {
			return false
		}
	}
	if task.DestinationHostID != "" {
		if _, err := h.hosts.AuthorizeLevel(actor, task.DestinationHostID, hosts.LevelOperate); err != nil {
			return false
		}
	}
	return true
}

// Admins can inspect durable task history after a host has been removed. The
// task service has already limited this lookup to the task owner or an admin;
// host authorization remains mandatory for task actions and all live resources.
func (h *WorkflowHandler) taskHostReadable(actor hosts.User, hostID string) bool {
	return actor.Role == "admin" || h.hostAllowed(actor, hostID)
}

func (h *WorkflowHandler) record(c *gin.Context, principal server.Principal, action, hostID, target, outcome string) {
	if h.audit != nil {
		_ = h.audit.Record(c.Request.Context(), audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: action, HostID: hostID, Target: target, Outcome: outcome})
	}
}
func (h *WorkflowHandler) taskError(c *gin.Context, err error) {
	attachCause(c, err)
	status, message := http.StatusInternalServerError, "task center unavailable"
	switch {
	case errors.Is(err, taskcenter.ErrDenied):
		status, message = http.StatusForbidden, "task access denied"
	case errors.Is(err, taskcenter.ErrNotFound):
		status, message = http.StatusNotFound, "task not found"
	case errors.Is(err, taskcenter.ErrInvalidTask):
		// An unknown status filter is the caller's mistake, not an outage.
		status, message = http.StatusBadRequest, "invalid task filter or task"
	case errors.Is(err, taskcenter.ErrInvalidTransition), errors.Is(err, taskcenter.ErrNotCancellable):
		status, message = http.StatusConflict, "task state does not allow this operation"
	case errors.Is(err, context.Canceled):
		// The page went away mid-request: nobody reads this answer.
		status, message = 499, "request cancelled"
	default:
		logctx.Error(c.Request.Context(), "task center request failed", "error", err)
	}
	c.JSON(status, gin.H{"success": false, "message": message})
}
func (h *WorkflowHandler) userError(c *gin.Context, err error) {
	attachCause(c, err)
	status, message := http.StatusInternalServerError, "user management failed"
	switch {
	case errors.Is(err, auth.ErrLastAdmin):
		status, message = http.StatusConflict, "cannot remove the last active admin"
	case errors.Is(err, auth.ErrUserNotFound):
		status, message = http.StatusNotFound, "user not found"
	case errors.Is(err, auth.ErrUserExists):
		status, message = http.StatusConflict, "user already exists"
	case errors.Is(err, auth.ErrUnavailable):
		status, message = http.StatusServiceUnavailable, "user management unavailable"
	case errors.Is(err, auth.ErrInvalidUserInput), errors.Is(err, auth.ErrWeakPassword):
		status, message = http.StatusBadRequest, err.Error()
	}
	c.JSON(status, gin.H{"success": false, "message": message})
}
func (h *WorkflowHandler) settingsError(c *gin.Context, err error) {
	attachCause(c, err)
	status, message := http.StatusInternalServerError, "settings unavailable"
	if errors.Is(err, settings.ErrInvalid) {
		status, message = http.StatusBadRequest, "settings are invalid"
	}
	c.JSON(status, gin.H{"success": false, "message": message})
}
func queryInt(value string, fallback int) int {
	parsed, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || parsed < 0 {
		return fallback
	}
	return parsed
}
