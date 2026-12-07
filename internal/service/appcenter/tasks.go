// Keeping an application in step with the task that acts on it.

package appcenter

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	coreapp "github.com/dapenginfo/server-panel-v4/internal/appcenter"
	coredeployment "github.com/dapenginfo/server-panel-v4/internal/deployment"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func (s *Service) syncTask(ctx context.Context, actor hosts.User, item coreapp.AppInstance) (coreapp.AppInstance, error) {
	if s.Deployment == nil {
		return item, nil
	}
	// Uninstall is synchronous and may be retried after the compose task has
	// already been removed from the task center. Do not dereference the stale
	// install task while completing that durable state transition.
	if item.Status == coreapp.InstanceRemoved || item.Status == coreapp.InstanceUninstalling {
		return item, nil
	}
	task, err := s.Deployment.Get(ctx, actor, item.DeploymentTaskID)
	if err != nil {
		return item, err
	}
	switch task.Status {
	case coredeployment.Completed:
		if item.Status == coreapp.InstanceInstalling || item.Status == coreapp.InstanceUpdating || item.Status == coreapp.InstanceRollingBack {
			item.Status = coreapp.InstanceRunning
			item.Health.Status = "healthy"
		}
	case coredeployment.Failed, coredeployment.Cancelled:
		if item.Status == coreapp.InstanceInstalling || item.Status == coreapp.InstanceUpdating || item.Status == coreapp.InstanceRollingBack {
			item.Status = coreapp.InstanceFailed
			item.Health.Status = "unhealthy"
			item.Health.Reason = task.Error
		}
		if deployments, historyErr := s.Instances.ListDeployments(ctx, item.ID); historyErr == nil {
			for _, deployment := range deployments {
				if deployment.TaskID == task.ID && (deployment.Operation == "upgrade" || deployment.Operation == "rollback") && deployment.FromVersion != "" {
					item.TemplateVersion = deployment.FromVersion
					break
				}
			}
		}
	case coredeployment.Rollback:
		item.Status = coreapp.InstanceRollingBack
	default:
		if item.Status != coreapp.InstanceUpdating && item.Status != coreapp.InstanceRollingBack {
			item.Status = coreapp.InstanceInstalling
		}
	}
	if task.PreState.Compose.File != "" {
		item.ComposeFile = task.PreState.Compose.File
	}
	item.UpdatedAt = s.now().UTC().Format(time.RFC3339Nano)
	updated, updateErr := s.Instances.Update(ctx, item)
	if updateErr != nil {
		return item, updateErr
	}
	item = updated
	if updater, ok := s.Instances.(coreapp.DeploymentStatusUpdater); ok && task.ID != "" {
		// Deployment history is part of the user-visible lifecycle contract;
		// reconcile it whenever the task is observed so it cannot remain in
		// the initial checking state after the worker has completed.
		if historyErr := updater.UpdateDeploymentStatus(ctx, item.ID, task.ID, string(task.Status), task.Error); historyErr != nil && !errors.Is(historyErr, coreapp.ErrInstanceNotFound) {
			return item, historyErr
		}
	}
	return item, nil
}

func managedProjectAction(operation string) bool {
	switch operation {
	case "start", "stop", "restart", "uninstall", "uninstall_delete_data":
		return true
	default:
		return false
	}
}

func managedProjectTaskActive(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "queued", "running", "paused", "cancelling":
		return true
	default:
		return false
	}
}

func (s *Service) latestAppAction(ctx context.Context, item coreapp.AppInstance) (coreapp.AppDeployment, bool, error) {
	if s == nil || s.Instances == nil {
		return coreapp.AppDeployment{}, false, nil
	}
	deployments, err := s.Instances.ListDeployments(ctx, item.ID)
	if err != nil {
		return coreapp.AppDeployment{}, false, err
	}
	for _, deployment := range deployments {
		if strings.TrimSpace(deployment.TaskID) == "" {
			continue
		}
		if managedProjectAction(deployment.Operation) {
			return deployment, true, nil
		}
		// A newer install/upgrade/rollback lifecycle supersedes an older
		// task-backed Docker lifecycle projection for the same instance.
		return coreapp.AppDeployment{}, false, nil
	}
	return coreapp.AppDeployment{}, false, nil
}

func (s *Service) ensureNoActiveAppAction(ctx context.Context, actor hosts.User, item coreapp.AppInstance, runtime DockerTaskRuntime) error {
	deployment, found, err := s.latestAppAction(ctx, item)
	if err != nil || !found {
		return err
	}
	if runtime == nil {
		runtime, _ = s.Docker.(DockerTaskRuntime)
	}
	if runtime == nil {
		if managedProjectTaskActive(deployment.Status) {
			return coreapp.ErrConflict
		}
		return nil
	}
	task, err := runtime.GetDockerTask(ctx, actor, deployment.TaskID)
	if err != nil {
		return err
	}
	if task.ID != deployment.TaskID || task.HostID != item.HostID || task.Source != "docker" {
		return coreapp.ErrInvalidConfiguration
	}
	if managedProjectTaskActive(task.Status) {
		return coreapp.ErrConflict
	}
	return nil
}

func (s *Service) syncDockerActionTask(ctx context.Context, actor hosts.User, item coreapp.AppInstance) (coreapp.AppInstance, error) {
	runtime, ok := s.Docker.(DockerTaskRuntime)
	if !ok {
		return item, nil
	}
	if item.Status == coreapp.InstanceInstalling || item.Status == coreapp.InstanceUpdating || item.Status == coreapp.InstanceRollingBack {
		return item, nil
	}
	deployment, found, err := s.latestAppAction(ctx, item)
	if err != nil || !found {
		return item, err
	}
	task, err := runtime.GetDockerTask(ctx, actor, deployment.TaskID)
	if err != nil {
		return item, err
	}
	if task.ID != deployment.TaskID || task.HostID != item.HostID || task.Source != "docker" {
		return item, coreapp.ErrInvalidConfiguration
	}
	if updater, ok := s.Instances.(coreapp.DeploymentStatusUpdater); ok && (deployment.Status != task.Status || deployment.Error != task.Error) {
		if err = updater.UpdateDeploymentStatus(ctx, item.ID, task.ID, task.Status, task.Error); err != nil && !errors.Is(err, coreapp.ErrInstanceNotFound) {
			return item, err
		}
	}
	if managedProjectTaskActive(task.Status) {
		return item, nil
	}
	if !isAppActionTaskTerminal(task.Status) {
		return item, nil
	}
	if task.Status == "success" {
		expected := coreapp.InstanceStopped
		if deployment.Operation == "start" || deployment.Operation == "restart" {
			expected = coreapp.InstanceRunning
		} else if strings.HasPrefix(deployment.Operation, "uninstall") {
			expected = coreapp.InstanceRemoved
		}
		if deployment.Status == task.Status {
			if strings.HasPrefix(deployment.Operation, "uninstall") && item.Status == expected && item.Health.Status == "unknown" {
				if s.Vault != nil {
					if vaultErr := s.Vault.Delete(ctx, item.ID); vaultErr != nil {
						return item, fmt.Errorf("application secret cleanup failed: %w", vaultErr)
					}
				}
				return item, nil
			}
			if deployment.Operation == "stop" && item.Status == expected && item.Health.Status == "unknown" {
				return item, nil
			}
			if (deployment.Operation == "start" || deployment.Operation == "restart") && ((item.Status == coreapp.InstanceRunning && item.Health.Status == "healthy") || (item.Status == coreapp.InstanceDegraded && item.Health.Status == "unhealthy")) {
				return item, nil
			}
		}
	} else if deployment.Status == task.Status && item.Status == coreapp.InstanceDegraded {
		return item, nil
	}
	switch task.Status {
	case "success":
		if deployment.Operation == "start" || deployment.Operation == "restart" {
			item.Status = coreapp.InstanceRunning
			item.Health = coreapp.AppHealth{Status: "unknown", Reason: "等待健康检查"}
		} else if strings.HasPrefix(deployment.Operation, "uninstall") {
			item.Status = coreapp.InstanceRemoved
			item.Health.Status = "unknown"
			if deployment.Operation == "uninstall_delete_data" {
				item.Health.Reason = "应用与受管数据已删除并核验"
			} else {
				item.Health.Reason = "应用已卸载；受管数据已保留并核验"
			}
		} else {
			item.Status = coreapp.InstanceStopped
			item.Health = coreapp.AppHealth{Status: "unknown", Reason: "应用已停止"}
		}
	default:
		// Deleting kept data can fail after the app is gone; it stays uninstalled.
		if item.Status == coreapp.InstanceRemoved {
			return item, nil
		}
		item.Status = coreapp.InstanceDegraded
		item.Health = coreapp.AppHealth{Status: "unhealthy", Reason: "应用操作未完成；请查看对应任务详情"}
	}
	item.UpdatedAt = s.now().UTC().Format(time.RFC3339Nano)
	updated, updateErr := s.Instances.Update(ctx, item)
	if updateErr != nil {
		return item, updateErr
	}
	s.record(ctx, actor, "app."+deployment.Operation+".task_sync", item.ID, item.HostID, task.Status)
	if task.Status == "success" && (deployment.Operation == "start" || deployment.Operation == "restart") {
		verified, healthErr := s.verifyHealthForInstance(ctx, actor, updated)
		if healthErr == nil {
			s.record(ctx, actor, "app.health.verify", item.ID, item.HostID, "success")
			return verified, nil
		}
		updated.Status = coreapp.InstanceDegraded
		updated.Health = coreapp.AppHealth{Status: "unhealthy", Reason: "启动后健康检查失败：" + redact(healthErr.Error()), CheckedAt: s.now().UTC().Format(time.RFC3339Nano)}
		updated.UpdatedAt = s.now().UTC().Format(time.RFC3339Nano)
		verified, updateErr = s.Instances.Update(ctx, updated)
		s.record(ctx, actor, "app.health.verify", item.ID, item.HostID, "failed")
		return verified, updateErr
	}
	if task.Status == "success" && strings.HasPrefix(deployment.Operation, "uninstall") && s.Vault != nil {
		if vaultErr := s.Vault.Delete(ctx, item.ID); vaultErr != nil {
			return updated, fmt.Errorf("application secret cleanup failed: %w", vaultErr)
		}
	}
	return updated, nil
}

func isAppActionTaskTerminal(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "success", "failed", "cancelled", "interrupted":
		return true
	default:
		return false
	}
}
