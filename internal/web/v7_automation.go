package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/automation"
	"github.com/dapenginfo/server-panel-v4/internal/backup"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/google/uuid"
)

const productionAutomationContent = `<main data-v7-automation><section class="card"><div class="panel-heading"><div><h2>自动化中心</h2><p class="panel-subtitle">Trigger → Task → Action；仅允许固定类型动作，不接受 Shell 文本。</p></div><span class="ui-status-badge" data-v7-automation-status>加载中</span></div><div class="form-grid"><div class="form-field"><label for="v7AutomationName">名称</label><input id="v7AutomationName" data-v7-automation-name placeholder="夜间巡检"></div><div class="form-field"><label for="v7AutomationTrigger">触发方式</label><select id="v7AutomationTrigger" data-v7-automation-trigger><option value="manual">手动</option><option value="schedule">定时</option></select></div><div class="form-field"><label for="v7AutomationSchedule">Cron（定时）</label><input id="v7AutomationSchedule" data-v7-automation-schedule placeholder="0 2 * * *"></div><div class="form-field"><label for="v7AutomationHost">主机 ID（巡检）</label><input id="v7AutomationHost" data-v7-automation-host placeholder="host-id"></div></div><div class="inline-actions"><button class="btn btn-primary btn-sm" type="button" data-v7-automation-create>创建巡检</button><button class="btn btn-secondary btn-sm" type="button" data-v7-automation-refresh>刷新</button></div><div class="table-wrap"><table class="table"><thead><tr><th>名称</th><th>触发</th><th>动作</th><th>状态</th><th>操作</th></tr></thead><tbody data-v7-automation-list><tr><td colspan="5" class="empty-hint">正在加载</td></tr></tbody></table></div></section></main><script src="/static/js/v6-api.js"></script><script src="/static/js/v7-automation-runtime.js"></script>`

func (s *Server) automationAPI(writer http.ResponseWriter, request *http.Request) {
	if s.services.Automation == nil || s.services.Auth == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "automation center unavailable")
		return
	}
	user, ok := s.currentAuthUser(writer, request)
	if !ok {
		return
	}
	if request.Method != http.MethodGet && !s.featureEnabled(request.Context(), "automation") {
		writeAPIError(writer, http.StatusForbidden, "automation is not enabled by license")
		return
	}
	path := strings.Trim(strings.TrimPrefix(request.URL.Path, "/api/v7/automation"), "/")
	if request.Method == http.MethodGet && path == "" {
		items, err := s.services.Automation.List(request.Context())
		if err != nil {
			writeAPIError(writer, http.StatusServiceUnavailable, "automation list unavailable")
			return
		}
		if user.Role != "admin" {
			visible := make([]automation.Workflow, 0, len(items))
			for _, item := range items {
				if s.authorizeAutomationWorkflow(user, item) == nil {
					visible = append(visible, item)
				}
			}
			items = visible
		}
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "workflows": items})
		return
	}
	if request.Method == http.MethodPost && path == "" {
		if user.Role != "admin" {
			writeAPIError(writer, http.StatusForbidden, "admin access required")
			return
		}
		var workflow automation.Workflow
		if !decodeAgentRequest(writer, request, &workflow) {
			return
		}
		item, err := s.services.Automation.Create(request.Context(), workflow)
		if err != nil {
			writeAPIError(writer, http.StatusBadRequest, err.Error())
			return
		}
		s.recordAudit(request.Context(), user, "automation.create", "", item.ID, "success", "automation workflow created")
		writeHostJSON(writer, http.StatusCreated, map[string]any{"success": true, "workflow": item})
		return
	}
	parts := strings.Split(path, "/")
	if len(parts) == 2 && parts[1] == "run" && request.Method == http.MethodPost {
		workflow, err := s.services.Automation.Get(request.Context(), parts[0])
		if err != nil {
			writeAPIError(writer, http.StatusNotFound, "automation workflow not found")
			return
		}
		if err := s.authorizeAutomationWorkflow(user, workflow); err != nil {
			writeAPIError(writer, http.StatusForbidden, "automation host access denied")
			return
		}
		var tracked taskcenter.Task
		if s.services.TaskCenter != nil {
			hostID := ""
			if len(workflow.Actions) > 0 {
				hostID = workflow.Actions[0].HostID
			}
			var createErr error
			tracked, createErr = s.services.TaskCenter.Create(request.Context(), taskcenter.Task{ID: uuid.NewString(), UserID: user.ID, Source: taskcenter.SourceAutomation, SourceID: workflow.ID, HostID: hostID, Name: "Automation " + workflow.Name})
			if createErr != nil {
				writeAPIError(writer, http.StatusInternalServerError, "automation task could not be created")
				return
			}
			if tracked, createErr = s.services.TaskCenter.Transition(request.Context(), user.ID, user.Role, tracked.ID, taskcenter.Running, "自动化执行中"); createErr != nil {
				writeAPIError(writer, http.StatusInternalServerError, "automation task could not enter running state")
				return
			}
		}
		run, runErr := s.services.Automation.Start(request.Context(), user.ID, workflow.ID, func(ctx context.Context, action automation.Action) error {
			return s.executeAutomationAction(ctx, user, action)
		})
		if runErr != nil {
			if s.services.TaskCenter != nil {
				failed, transitionErr := s.services.TaskCenter.Transition(request.Context(), user.ID, user.Role, tracked.ID, taskcenter.Failed, runErr.Error())
				if transitionErr != nil {
					s.recordAudit(request.Context(), user, "automation.run", "", workflow.ID, "failed", "automation action failed and task state could not be persisted")
					writeAPIError(writer, http.StatusInternalServerError, "automation task state could not be persisted")
					return
				}
				tracked = failed
				_ = s.services.TaskCenter.AddLog(request.Context(), user.ID, user.Role, tracked.ID, "error", runErr.Error())
			}
			s.recordAudit(request.Context(), user, "automation.run", "", workflow.ID, "failed", "automation action failed")
			writeHostJSON(writer, http.StatusBadGateway, map[string]any{"success": false, "run": run, "task": tracked})
			return
		}
		if s.services.TaskCenter != nil {
			success, transitionErr := s.services.TaskCenter.Transition(request.Context(), user.ID, user.Role, tracked.ID, taskcenter.Success, "自动化执行完成")
			if transitionErr != nil {
				s.recordAudit(request.Context(), user, "automation.run", "", workflow.ID, "failed", "automation completed but task state could not be persisted")
				writeAPIError(writer, http.StatusInternalServerError, "automation task state could not be persisted")
				return
			}
			tracked = success
			_ = s.services.TaskCenter.AddLog(request.Context(), user.ID, user.Role, tracked.ID, "info", "automation completed")
		}
		s.recordAudit(request.Context(), user, "automation.run", "", workflow.ID, "success", "automation workflow completed")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "run": run, "task": tracked})
		return
	}
	if len(parts) != 1 || parts[0] == "" || user.Role != "admin" {
		writeAPIError(writer, http.StatusForbidden, "admin access required")
		return
	}
	if request.Method == http.MethodDelete {
		if err := s.services.Automation.Delete(request.Context(), parts[0]); err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, automation.ErrMissing) {
				status = http.StatusNotFound
			}
			writeAPIError(writer, status, err.Error())
			return
		}
		s.recordAudit(request.Context(), user, "automation.delete", "", parts[0], "success", "automation workflow deleted")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true})
		return
	}
	if request.Method == http.MethodPatch {
		var input struct {
			Enabled *bool `json:"enabled"`
		}
		if !decodeAgentRequest(writer, request, &input) || input.Enabled == nil {
			writeAPIError(writer, http.StatusBadRequest, "enabled is required")
			return
		}
		item, err := s.services.Automation.SetEnabled(request.Context(), parts[0], *input.Enabled)
		if err != nil {
			writeAPIError(writer, http.StatusBadRequest, err.Error())
			return
		}
		s.recordAudit(request.Context(), user, "automation.toggle", "", item.ID, "success", "automation workflow state changed")
		writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "workflow": item})
		return
	}
	writeAPIError(writer, http.StatusMethodNotAllowed, "automation method not allowed")
}

func (s *Server) authorizeAutomationWorkflow(user auth.User, workflow automation.Workflow) error {
	if user.Role == "admin" {
		return nil
	}
	if s.services.Hosts == nil {
		return errors.New("host access unavailable")
	}
	for _, action := range workflow.Actions {
		if action.Type == "backup" {
			return errors.New("backup automation requires admin")
		}
		if action.HostID != "" {
			if _, err := s.services.Hosts.AuthorizeHost(toHostUser(user), action.HostID); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Server) executeAutomationAction(ctx context.Context, user auth.User, action automation.Action) error {
	switch action.Type {
	case "health_check":
		if s.services.HealthChecks == nil {
			return errors.New("health check unavailable")
		}
		_, err := s.services.HealthChecks.Run(ctx, toHostUser(user), action.HostID)
		return err
	case "backup":
		if s.services.Backups == nil {
			return errors.New("backup unavailable")
		}
		_, err := s.services.Backups.Create(ctx, backup.Kind(action.Target))
		return err
	case "log_cleanup":
		if s.services.LogCenter == nil {
			return errors.New("log center unavailable")
		}
		days, err := strconv.Atoi(action.Target)
		if err != nil || days < 1 || days > 365 {
			return errors.New("log cleanup retention is invalid")
		}
		_, err = s.services.LogCenter.PurgeBefore(ctx, time.Now().UTC().AddDate(0, 0, -days))
		return err
	default:
		return errors.New("automation action is not enabled")
	}
}

func (s *Server) runDueBackupPolicies(ctx context.Context, actor auth.User, now time.Time) {
	if s == nil {
		return
	}
	if s.services.Backups != nil && s.services.BackupPolicies != nil {
		for _, policy := range s.services.BackupPolicies.List(ctx) {
			if !policy.Enabled {
				continue
			}
			record, created, err := s.services.Backups.RunPolicy(ctx, policy, now)
			if err != nil {
				s.recordAudit(ctx, actor, "backup.policy.run", "", policy.ID, "failed", "scheduled backup policy failed")
				continue
			}
			if !created {
				continue
			}
			var tracked taskcenter.Task
			if s.services.TaskCenter != nil {
				tracked, err = s.services.TaskCenter.Create(ctx, taskcenter.Task{ID: uuid.NewString(), UserID: actor.ID, Source: taskcenter.SourceAutomation, SourceID: policy.ID, Name: "Backup policy " + policy.Name})
				if err == nil {
					tracked, err = s.services.TaskCenter.Transition(ctx, actor.ID, actor.Role, tracked.ID, taskcenter.Running, "备份策略执行中")
				}
				if err == nil {
					_, err = s.services.TaskCenter.Transition(ctx, actor.ID, actor.Role, tracked.ID, taskcenter.Success, "备份完成: "+record.Name)
				}
			}
			if err != nil {
				s.recordAudit(ctx, actor, "backup.policy.run", "", policy.ID, "failed", "scheduled backup task tracking failed")
				continue
			}
			s.recordAudit(ctx, actor, "backup.policy.run", "", policy.ID, "success", "scheduled backup policy completed")
		}
	}
	if s.services.BackupCenter != nil {
		policies, err := s.services.BackupCenter.ListPolicies(ctx)
		if err != nil {
			return
		}
		for _, policy := range policies {
			artifact, _, created, err := s.services.BackupCenter.RunPolicy(ctx, toHostUser(actor), policy, now)
			if err != nil {
				s.recordAudit(ctx, actor, "backup.policy.run", "", policy.ID, "failed", "V8.8 scheduled backup policy failed")
				continue
			}
			if created {
				s.recordAudit(ctx, actor, "backup.policy.run", "", policy.ID, "success", "V8.8 scheduled backup policy completed: "+artifact.Name)
			}
		}
	}
}

// StartAutomationScheduler runs the small, typed automation set in-process.
// The scheduler is context-owned and keeps task/audit state on the same seams
// as manually triggered workflows. It never evaluates shell text or arbitrary
// cron commands.
func (s *Server) StartAutomationScheduler(ctx context.Context, userID string, interval time.Duration) {
	if s == nil || (s.services.Automation == nil && s.services.BackupPolicies == nil && s.services.BackupCenter == nil) {
		return
	}
	if interval <= 0 {
		interval = time.Minute
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				actor := auth.User{ID: userID, Role: "admin"}
				items := []automation.Workflow{}
				if s.services.Automation != nil {
					listed, err := s.services.Automation.List(ctx)
					if err == nil {
						items = listed
					}
				}
				for _, workflow := range items {
					if !workflow.Due(now) {
						continue
					}
					day := now.UTC().Truncate(24 * time.Hour)
					alreadyRun, runCheckErr := s.services.Automation.HasRunSince(ctx, workflow.ID, day)
					if runCheckErr != nil || alreadyRun {
						continue
					}
					var tracked taskcenter.Task
					var trackingErr error
					if s.services.TaskCenter != nil {
						hostID := ""
						if len(workflow.Actions) > 0 {
							hostID = workflow.Actions[0].HostID
						}
						tracked, trackingErr = s.services.TaskCenter.Create(ctx, taskcenter.Task{ID: uuid.NewString(), UserID: actor.ID, Source: taskcenter.SourceAutomation, SourceID: workflow.ID, HostID: hostID, Name: "Automation " + workflow.Name})
						if trackingErr == nil {
							tracked, trackingErr = s.services.TaskCenter.Transition(ctx, actor.ID, actor.Role, tracked.ID, taskcenter.Running, "自动化执行中")
						}
						if trackingErr != nil {
							continue
						}
					}
					_, runErr := s.services.Automation.Start(ctx, actor.ID, workflow.ID, func(actionCtx context.Context, action automation.Action) error {
						return s.executeAutomationAction(actionCtx, actor, action)
					})
					if runErr != nil {
						if s.services.TaskCenter != nil {
							_, _ = s.services.TaskCenter.Transition(ctx, actor.ID, actor.Role, tracked.ID, taskcenter.Failed, runErr.Error())
						}
						s.recordAudit(ctx, actor, "automation.schedule", "", workflow.ID, "failed", "scheduled automation failed")
						continue
					}
					if s.services.TaskCenter != nil {
						_, _ = s.services.TaskCenter.Transition(ctx, actor.ID, actor.Role, tracked.ID, taskcenter.Success, "自动化执行完成")
					}
					s.recordAudit(ctx, actor, "automation.schedule", "", workflow.ID, "success", "scheduled automation completed")
				}
				// Backup policies are persisted independently from automation
				// workflows and use the same context-owned scheduler lifecycle.
				s.runDueBackupPolicies(ctx, actor, now)
			}
		}
	}()
}
