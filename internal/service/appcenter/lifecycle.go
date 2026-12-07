// Changing an installed application: its configuration, upgrade, rollback and
// uninstall, and the deployments behind them.

package appcenter

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	coreapp "github.com/dapenginfo/server-panel-v4/internal/appcenter"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func (s *Service) UpdateConfig(ctx context.Context, actor hosts.User, id string, input ConfigUpdateInput) (coreapp.AppInstance, error) {
	if !isAdmin(actor) {
		return coreapp.AppInstance{}, coreapp.ErrPermissionDenied
	}
	if !input.Confirm {
		return coreapp.AppInstance{}, coreapp.ErrConfirmation
	}
	release, lockErr := s.acquireOperation(ctx, id, "update_config")
	if lockErr != nil {
		return coreapp.AppInstance{}, lockErr
	}
	defer release()
	item, err := s.GetInstance(ctx, actor, id)
	if err != nil {
		return coreapp.AppInstance{}, err
	}
	if item.Status == coreapp.InstanceStopped {
		return item, fmt.Errorf("%w: 请先启动应用再更新运行配置", coreapp.ErrConflict)
	}
	brokerManaged := isBrokerManagedProject(item)
	if err = s.ensureNoActiveAppAction(ctx, actor, item, nil); err != nil {
		return coreapp.AppInstance{}, err
	}
	template, err := s.GetTemplate(ctx, item.TemplateID)
	if err != nil {
		return coreapp.AppInstance{}, err
	}
	fields := map[string]coreapp.ConfigField{}
	for _, field := range append(append([]coreapp.ConfigField{}, template.Variables...), template.Secrets...) {
		fields[field.Key] = field
	}
	secretValues := map[string]string{}
	publicValues := map[string]any{}
	for key, value := range input.Values {
		field, ok := fields[key]
		if !ok || !field.Mutable {
			return coreapp.AppInstance{}, fmt.Errorf("%w: %s", coreapp.ErrInvalidConfiguration, key)
		}
		if err = coreapp.ValidateConfigField(field, value); err != nil {
			return coreapp.AppInstance{}, err
		}
		if coreapp.IsSecretConfigField(field) {
			if strings.TrimSpace(fmt.Sprint(value)) == "" {
				continue
			}
			secretValues[key] = fmt.Sprint(value)
		} else {
			publicValues[key] = value
		}
	}
	nextPorts := portMap(item.Ports)
	for name, hostPort := range input.Ports {
		spec, ok := findTemplatePort(template, name)
		if !ok || !spec.Mutable || hostPort < 1 || hostPort > 65535 {
			return coreapp.AppInstance{}, coreapp.ErrInvalidConfiguration
		}
		nextPorts[name] = hostPort
	}
	nextVolumes := volumeMap(item.Volumes)
	if brokerManaged && len(input.Volumes) > 0 {
		return coreapp.AppInstance{}, coreapp.ErrInvalidConfiguration
	}
	host, err := s.Hosts.AuthorizeHost(actor, item.HostID)
	if err != nil {
		return coreapp.AppInstance{}, err
	}
	managedRoot := ""
	if !brokerManaged {
		managedRoot, err = s.managedApplicationRoot(ctx, actor, host, template.ID, item.ID)
		if err != nil {
			return coreapp.AppInstance{}, err
		}
	}
	for name, hostPath := range input.Volumes {
		spec, ok := findTemplateVolume(template, name)
		pathAllowed := coreapp.PathAllowed(hostPath, spec.AllowedRoots)
		if managedRoot != "" {
			pathAllowed = strictManagedChild(managedRoot, hostPath)
		}
		if !ok || !spec.Mutable || !pathAllowed {
			return coreapp.AppInstance{}, coreapp.ErrInvalidConfiguration
		}
		nextVolumes[name] = hostPath
	}
	var ports []coreapp.PortBinding
	var volumes []coreapp.VolumeBinding
	if brokerManaged {
		ports, _, err = bindingsWithManagedRoot(template, nextPorts, nil, "")
		volumes = append([]coreapp.VolumeBinding(nil), item.Volumes...)
	} else {
		ports, volumes, err = bindingsWithManagedRoot(template, nextPorts, nextVolumes, managedRoot)
	}
	if err != nil {
		return coreapp.AppInstance{}, err
	}
	previousConfig, err := s.Instances.LoadConfig(ctx, item.ID)
	if err != nil {
		return coreapp.AppInstance{}, err
	}
	if s.Applier == nil {
		if _, ok := s.Deployment.(ApplicationDeploymentRuntime); !ok {
			// Do not persist a change that cannot be applied. This keeps the
			// validate/diff/confirm/apply contract honest for custom runtimes.
			return item, coreapp.ErrUnsupported
		}
	}
	if len(secretValues) > 0 && s.Vault == nil {
		return item, coreapp.ErrUnsupported
	}
	previousSecrets := map[string]string{}
	for key := range secretValues {
		if containsString(previousConfig.SecretKeys, key) {
			value, getErr := s.Vault.Get(ctx, item.ID, key)
			if getErr != nil {
				return coreapp.AppInstance{}, coreapp.ErrUnsupported
			}
			previousSecrets[key] = value
		}
	}
	return s.applyConfigurationUpdate(ctx, actor, item, previousConfig, previousSecrets, publicValues, secretValues, ports, volumes, template)
}

func (s *Service) Upgrade(ctx context.Context, actor hosts.User, id string, confirm bool) (coreapp.AppInstance, coreapp.AppDeployment, error) {
	if !isAdmin(actor) {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrPermissionDenied
	}
	if !confirm {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrConfirmation
	}
	release, lockErr := s.acquireOperation(ctx, id, "upgrade")
	if lockErr != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, lockErr
	}
	defer release()
	item, err := s.GetInstance(ctx, actor, id)
	if err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	if err = s.ensureNoActiveAppAction(ctx, actor, item, nil); err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	template, err := s.GetTemplate(ctx, item.TemplateID)
	if err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	latest := template.CurrentVersion()
	if latest.Version == item.TemplateVersion {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrNoNewerVersion
	}
	if latest.Version == "" || latest.DeploymentID == "" {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrUnsupported
	}
	preflight, err := s.Preflight(ctx, actor, template.ID, item.HostID, portMap(item.Ports))
	if err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	if !preflight.CanInstall {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrPreflightBlocked
	}
	task, err := s.createDeploymentTask(ctx, actor, latest.DeploymentID, item.HostID, item.ID)
	if err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	previousVersion := item.TemplateVersion
	item.TemplateVersion, item.Status, item.DeploymentTaskID, item.UpdatedAt = latest.Version, coreapp.InstanceUpdating, task.ID, s.now().UTC().Format(time.RFC3339Nano)
	item, err = s.Instances.Update(ctx, item)
	if err != nil {
		s.cancelTask(ctx, actor, task.ID)
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	started, err := s.Deployment.Start(ctx, actor, task.ID)
	if err != nil {
		item.TemplateVersion, item.Status = previousVersion, coreapp.InstanceFailed
		item.UpdatedAt = s.now().UTC().Format(time.RFC3339Nano)
		if rollbackErr := func() error { _, updateErr := s.Instances.Update(ctx, item); return updateErr }(); rollbackErr != nil {
			err = errors.Join(err, rollbackErr)
		}
		s.cancelTask(ctx, actor, task.ID)
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	item.DeploymentTaskID = started.ID
	item.UpdatedAt = s.now().UTC().Format(time.RFC3339Nano)
	item, err = s.Instances.Update(ctx, item)
	if err != nil {
		s.cancelTask(ctx, actor, started.ID)
		s.record(ctx, actor, "app.upgrade.state_sync", item.ID, item.HostID, "failed")
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, fmt.Errorf("application upgrade state sync failed: %w", err)
	}
	deployment := coreapp.AppDeployment{InstanceID: item.ID, TaskID: started.ID, Operation: "upgrade", FromVersion: previousVersion, ToVersion: latest.Version, Status: string(started.Status), CreatedAt: item.UpdatedAt, UpdatedAt: item.UpdatedAt}
	deployment, err = s.Instances.AddDeployment(ctx, deployment)
	if err != nil {
		s.cancelTask(ctx, actor, started.ID)
		s.record(ctx, actor, "app.upgrade.state_sync", item.ID, item.HostID, "failed")
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, fmt.Errorf("application upgrade history sync failed: %w", err)
	}
	s.record(ctx, actor, "app.upgrade", item.ID, item.HostID, "success")
	return item, deployment, nil
}

func (s *Service) Rollback(ctx context.Context, actor hosts.User, id string, confirm bool) (coreapp.AppInstance, coreapp.AppDeployment, error) {
	if !isAdmin(actor) {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrPermissionDenied
	}
	if !confirm {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrConfirmation
	}
	release, lockErr := s.acquireOperation(ctx, id, "rollback")
	if lockErr != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, lockErr
	}
	defer release()
	item, err := s.GetInstance(ctx, actor, id)
	if err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	if err = s.ensureNoActiveAppAction(ctx, actor, item, nil); err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	if item.DeploymentTaskID == "" || s.Deployment == nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrUnsupported
	}
	template, templateErr := s.GetTemplate(ctx, item.TemplateID)
	if templateErr != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, templateErr
	}
	targetVersion := s.previousVersion(ctx, item.ID, item.TemplateVersion)
	if targetVersion != "" {
		if _, ok := template.Version(targetVersion); !ok {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrUnsupported
		}
		if _, ok := s.Deployment.(ApplicationDeploymentRuntime); !ok {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrUnsupported
		}
		preflight, preflightErr := s.Preflight(ctx, actor, template.ID, item.HostID, portMap(item.Ports))
		if preflightErr != nil {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, preflightErr
		}
		if !preflight.CanInstall {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrPreflightBlocked
		}
		version, _ := template.Version(targetVersion)
		task, taskErr := s.createDeploymentTask(ctx, actor, version.DeploymentID, item.HostID, item.ID)
		if taskErr != nil {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, taskErr
		}
		previousItem := item
		item.TemplateVersion, item.Status, item.DeploymentTaskID, item.UpdatedAt = targetVersion, coreapp.InstanceRollingBack, task.ID, s.now().UTC().Format(time.RFC3339Nano)
		item, err = s.Instances.Update(ctx, item)
		if err != nil {
			s.cancelTask(ctx, actor, task.ID)
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
		}
		started, startErr := s.Deployment.Start(ctx, actor, task.ID)
		if startErr != nil {
			if restoreErr := func() error { _, updateErr := s.Instances.Update(ctx, previousItem); return updateErr }(); restoreErr != nil {
				startErr = errors.Join(startErr, restoreErr)
			}
			s.cancelTask(ctx, actor, task.ID)
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, startErr
		}
		item.DeploymentTaskID, item.UpdatedAt = started.ID, s.now().UTC().Format(time.RFC3339Nano)
		item, err = s.Instances.Update(ctx, item)
		if err != nil {
			s.cancelTask(ctx, actor, started.ID)
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, fmt.Errorf("application rollback state sync failed: %w", err)
		}
		deployment := coreapp.AppDeployment{InstanceID: item.ID, TaskID: started.ID, Operation: "rollback", FromVersion: previousItem.TemplateVersion, ToVersion: targetVersion, Status: string(started.Status), CreatedAt: item.UpdatedAt, UpdatedAt: item.UpdatedAt}
		deployment, err = s.Instances.AddDeployment(ctx, deployment)
		if err != nil {
			s.cancelTask(ctx, actor, started.ID)
			_, restoreErr := s.Instances.Update(ctx, previousItem)
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, errors.Join(err, restoreErr)
		}
		s.record(ctx, actor, "app.rollback", item.ID, item.HostID, "success")
		return item, deployment, nil
	}
	// With no earlier version this only cleans up a failed deployment. On a
	// working application it would restore nothing and mark it failed.
	if item.Status != coreapp.InstanceFailed {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrNoRollbackTarget
	}
	task, err := s.Deployment.Rollback(ctx, actor, item.DeploymentTaskID, true)
	if err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	item.Status = coreapp.InstanceRollingBack
	item.UpdatedAt = s.now().UTC().Format(time.RFC3339Nano)
	item, err = s.Instances.Update(ctx, item)
	if err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, fmt.Errorf("application rollback state sync failed: %w", err)
	}
	deployment := coreapp.AppDeployment{InstanceID: item.ID, TaskID: task.ID, Operation: "rollback", FromVersion: item.TemplateVersion, Status: string(task.Status), CreatedAt: item.UpdatedAt, UpdatedAt: item.UpdatedAt}
	deployment, err = s.Instances.AddDeployment(ctx, deployment)
	if err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	s.record(ctx, actor, "app.rollback", item.ID, item.HostID, "success")
	return item, deployment, nil
}

func (s *Service) previousVersion(ctx context.Context, instanceID, currentVersion string) string {
	if s == nil || s.Instances == nil {
		return ""
	}
	items, err := s.Instances.ListDeployments(ctx, instanceID)
	if err != nil {
		return ""
	}
	for _, item := range items {
		if (item.Operation == "upgrade" || item.Operation == "rollback") && item.ToVersion == currentVersion && item.FromVersion != "" && item.FromVersion != currentVersion {
			return item.FromVersion
		}
	}
	return ""
}

func (s *Service) Uninstall(ctx context.Context, actor hosts.User, id string, confirm, deleteData, deleteDataConfirm bool) (coreapp.AppInstance, coreapp.AppDeployment, error) {
	if !isAdmin(actor) {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrPermissionDenied
	}
	if !confirm {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrConfirmation
	}
	if deleteData && !deleteDataConfirm {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrConfirmation
	}
	release, lockErr := s.acquireOperation(ctx, id, "uninstall")
	if lockErr != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, lockErr
	}
	defer release()
	item, err := s.GetInstance(ctx, actor, id)
	if err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	brokerManaged := isBrokerManagedProject(item)
	if err = s.ensureNoActiveAppAction(ctx, actor, item, nil); err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	if s.Docker == nil || (item.ComposeFile == "" && !brokerManaged) {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, errMissingComposeFile
	}
	if brokerManaged {
		runtime, ok := s.Docker.(DockerTaskRuntime)
		if !ok {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrUnsupported
		}
		if err = s.ensureNoActiveAppAction(ctx, actor, item, runtime); err != nil {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
		}
		request := protocol.DockerRequest{Action: "project_uninstall", ProjectName: item.ComposeProject, DeleteData: deleteData, Confirm: true}
		operation := "uninstall"
		if deleteData {
			operation = "uninstall_delete_data"
		}
		var deployment coreapp.AppDeployment
		task, submitErr := runtime.SubmitDockerMutation(ctx, actor, item.HostID, request, func(task DockerMutationTask) error {
			if task.ID == "" || task.UserID != actor.ID || task.HostID != item.HostID || task.Source != "docker" || task.Status == "" {
				return coreapp.ErrInvalidConfiguration
			}
			now := s.now().UTC().Format(time.RFC3339Nano)
			deployment, err = s.Instances.AddDeployment(ctx, coreapp.AppDeployment{
				InstanceID: item.ID, TaskID: task.ID, Operation: operation, Status: task.Status,
				FromVersion: item.TemplateVersion, CreatedAt: now, UpdatedAt: now,
			})
			if err != nil {
				return err
			}
			// Deleting data kept by an earlier uninstall: the app stays uninstalled
			// whether or not the deletion works.
			if item.Status != coreapp.InstanceRemoved {
				item.Status = coreapp.InstanceUninstalling
			}
			reason := "容器停止任务已排队；数据将保留"
			if deleteData {
				reason = "容器与受管数据删除任务已排队"
			}
			item.Health = coreapp.AppHealth{Status: "unknown", Reason: reason}
			item.UpdatedAt = now
			_, err = s.Instances.Update(ctx, item)
			return err
		})
		if submitErr != nil {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, submitErr
		}
		if task.ID == "" || task.UserID != actor.ID || task.HostID != item.HostID || task.Source != "docker" || deployment.TaskID != task.ID {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrInvalidConfiguration
		}
		s.record(ctx, actor, "app.uninstall.accepted", item.ID, item.HostID, string(task.Status))
		return item, deployment, nil
	}
	request := protocol.DockerRequest{Action: "compose_down", ComposeFile: item.ComposeFile, Confirm: true}
	// Older path-based installations retain the existing synchronous cleanup
	// flow. Newly installed managed projects use the durable task path above.
	response, actionErr := s.Docker.Action(ctx, actor, item.HostID, request)
	if actionErr != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, actionErr
	}
	if !response.Success {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, fmt.Errorf("%w: %s", coreapp.ErrConflict, redact(response.Error))
	}
	if deleteData {
		if s.Data == nil {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrUnsupported
		}
		template, templateErr := s.GetTemplate(ctx, item.TemplateID)
		if templateErr != nil {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, templateErr
		}
		host, hostErr := s.Hosts.AuthorizeHost(actor, item.HostID)
		if hostErr != nil {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, hostErr
		}
		managedRoot, rootErr := s.managedApplicationRoot(ctx, actor, host, item.TemplateID, item.ID)
		if rootErr != nil {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, rootErr
		}
		for _, volume := range item.Volumes {
			spec, ok := findTemplateVolume(template, volume.Name)
			pathAllowed := coreapp.PathAllowed(volume.HostPath, spec.AllowedRoots)
			if !pathAllowed && managedRoot != "" {
				pathAllowed = strictManagedChild(managedRoot, volume.HostPath)
			}
			if !ok || !volume.Persistent || !pathAllowed {
				return coreapp.AppInstance{}, coreapp.AppDeployment{}, coreapp.ErrInvalidConfiguration
			}
			if err = s.Data.RemoveData(ctx, actor, item.HostID, volume.HostPath); err != nil {
				item.Status = coreapp.InstanceUninstalling
				item.Health = coreapp.AppHealth{Status: "unknown", Reason: "应用已停止，但数据删除未完成"}
				item.UpdatedAt = s.now().UTC().Format(time.RFC3339Nano)
				_, stateErr := s.Instances.Update(ctx, item)
				return coreapp.AppInstance{}, coreapp.AppDeployment{}, errors.Join(err, stateErr)
			}
		}
	}
	item.Status = coreapp.InstanceRemoved
	reason := "应用已卸载，数据目录保留"
	if deleteData {
		reason = "应用与持久化数据已删除"
	}
	item.Health = coreapp.AppHealth{Status: "unknown", Reason: reason}
	item.UpdatedAt = s.now().UTC().Format(time.RFC3339Nano)
	item, err = s.Instances.Update(ctx, item)
	if err != nil {
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, err
	}
	if s.Vault != nil {
		if vaultErr := s.Vault.Delete(ctx, item.ID); vaultErr != nil {
			return coreapp.AppInstance{}, coreapp.AppDeployment{}, fmt.Errorf("application secret cleanup failed: %w", vaultErr)
		}
	}
	deployment := coreapp.AppDeployment{InstanceID: item.ID, Operation: "uninstall", Status: "completed", FromVersion: item.TemplateVersion, CreatedAt: item.UpdatedAt, UpdatedAt: item.UpdatedAt}
	deployment, err = s.Instances.AddDeployment(ctx, deployment)
	if err != nil {
		s.record(ctx, actor, "app.uninstall.state_sync", item.ID, item.HostID, "failed")
		return coreapp.AppInstance{}, coreapp.AppDeployment{}, fmt.Errorf("application uninstall history sync failed: %w", err)
	}
	s.record(ctx, actor, "app.uninstall", item.ID, item.HostID, "success")
	return item, deployment, nil
}

func (s *Service) Deployments(ctx context.Context, actor hosts.User, id string) ([]coreapp.AppDeployment, error) {
	item, err := s.GetInstance(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	return s.Instances.ListDeployments(ctx, item.ID)
}
