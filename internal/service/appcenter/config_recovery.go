package appcenter

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	coreapp "github.com/dapenginfo/server-panel-v4/internal/appcenter"
	coredeployment "github.com/dapenginfo/server-panel-v4/internal/deployment"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/google/uuid"
	"maps"
	"reflect"
	"sort"
	"time"
)

const configRecoveryKey = coreapp.ConfigRecoveryKey

var errConfigRecovery = errors.New("应用配置更新尚未恢复，请等待恢复完成后重试")

type configRecovery struct {
	ID              string                   `json:"id"`
	Phase           string                   `json:"phase"`
	TaskID          string                   `json:"taskId,omitempty"`
	UserID          string                   `json:"userId"`
	ReservedTask    bool                     `json:"reservedTask"`
	Previous        coreapp.AppInstance      `json:"previous"`
	PreviousConfig  coreapp.AppConfiguration `json:"previousConfig"`
	PreviousSecrets map[string]string        `json:"previousSecrets"`
	ChangedSecrets  []string                 `json:"changedSecrets"`
	Desired         coreapp.AppConfiguration `json:"desired"`
	DesiredSecrets  map[string]string        `json:"desiredSecrets"`
	DesiredPorts    []coreapp.PortBinding    `json:"desiredPorts"`
	DesiredVolumes  []coreapp.VolumeBinding  `json:"desiredVolumes"`
}

func (s *Service) loadConfigRecovery(ctx context.Context, id string) (*configRecovery, error) {
	if s.Vault == nil {
		return nil, s.checkUnreadableConfigRecovery(ctx, id)
	}
	value, err := s.Vault.Get(ctx, id, configRecoveryKey)
	if errors.Is(err, coreapp.ErrUnsupported) {
		return nil, s.checkUnreadableConfigRecovery(ctx, id)
	}
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, coreapp.ErrInstanceNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var journal configRecovery
	if err := json.Unmarshal([]byte(value), &journal); err != nil {
		return nil, errConfigRecovery
	}
	if journal.ID == "" || journal.Previous.ID != id {
		return nil, errConfigRecovery
	}
	return &journal, nil
}

func (s *Service) checkUnreadableConfigRecovery(ctx context.Context, id string) error {
	if store, ok := s.Instances.(interface {
		HasConfigRecovery(context.Context, string) (bool, error)
	}); ok {
		exists, err := store.HasConfigRecovery(ctx, id)
		if err != nil {
			return err
		}
		if exists {
			return errConfigRecovery
		}
	}
	return nil
}

func (s *Service) saveConfigRecovery(ctx context.Context, j *configRecovery) error {
	if s.Vault == nil {
		return coreapp.ErrUnsupported
	}
	value, err := json.Marshal(j)
	if err != nil {
		return err
	}
	return s.Vault.Put(ctx, j.Previous.ID, configRecoveryKey, string(value))
}

func (s *Service) replaceConfiguration(ctx context.Context, id string, config coreapp.AppConfiguration) error {
	if writer, ok := s.Instances.(coreapp.ConfigurationReplacer); ok {
		return writer.ReplaceConfig(ctx, id, config)
	}
	// Injected adapters remain supported; the durable journal compensates a
	// partial write. Production repositories implement the atomic interface.
	previous, err := s.Instances.LoadConfig(ctx, id)
	if err != nil {
		return err
	}
	for key := range previous.Values {
		if err := s.Instances.DeleteConfig(ctx, id, key); err != nil {
			return err
		}
	}
	for _, key := range previous.SecretKeys {
		if err := s.Instances.DeleteConfig(ctx, id, key); err != nil {
			return err
		}
	}
	for key, value := range config.Values {
		if err := s.Instances.SaveConfig(ctx, id, key, value, false); err != nil {
			return err
		}
	}
	for _, key := range config.SecretKeys {
		if err := s.Instances.SaveConfig(ctx, id, key, nil, true); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) restoreConfigRecovery(ctx context.Context, j *configRecovery) (coreapp.AppInstance, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	for _, key := range j.ChangedSecrets {
		var err error
		if old, ok := j.PreviousSecrets[key]; ok {
			err = s.Vault.Put(ctx, j.Previous.ID, key, old)
		} else {
			err = s.Vault.DeleteKey(ctx, j.Previous.ID, key)
		}
		if err != nil {
			return coreapp.AppInstance{}, err
		}
	}
	if err := s.replaceConfiguration(ctx, j.Previous.ID, j.PreviousConfig); err != nil {
		return coreapp.AppInstance{}, err
	}
	return s.Instances.Update(ctx, j.Previous)
}

func (s *Service) reconcileConfigLocked(ctx context.Context, actor hosts.User, item coreapp.AppInstance, j *configRecovery) (coreapp.AppInstance, error) {
	if actor.ID != j.UserID && j.UserID != "" {
		if s.ResolveUser == nil {
			return s.markConfigRecovery(ctx, item)
		}
		current, err := s.ResolveUser(ctx, j.UserID)
		if err != nil || !isAdmin(current) {
			return s.markConfigRecovery(ctx, item)
		}
		actor = current
	}
	if j.TaskID == "" {
		if j.Phase != "prepared" {
			return s.markConfigRecovery(ctx, item)
		}
		restored, err := s.restoreConfigRecovery(ctx, j)
		if err != nil {
			return item, err
		}
		return restored, s.Vault.DeleteKey(ctx, item.ID, configRecoveryKey)
	}
	if s.Deployment == nil {
		return item, errConfigRecovery
	}
	task, err := s.Deployment.Get(ctx, actor, j.TaskID)
	if j.Phase == "restore_prepared" || (j.Phase == "restoring" && err == nil && task.Status == coredeployment.Pending) {
		if errors.Is(err, coredeployment.ErrTaskNotFound) && j.ReservedTask {
			template, e := s.GetTemplate(ctx, j.Previous.TemplateID)
			if e != nil {
				return s.markConfigRecovery(ctx, item)
			}
			version, ok := template.Version(j.Previous.TemplateVersion)
			if !ok {
				return s.markConfigRecovery(ctx, item)
			}
			task, err = s.createConfigTask(ctx, actor, version.DeploymentID, j)
		}
		if err != nil || task.Status != coredeployment.Pending {
			return s.markConfigRecovery(ctx, item)
		}
		// The journal may have been saved just before a crash, while its
		// task is still Pending. Restore the old bindings then start exactly
		// this reserved recovery task, rather than cancelling recovery.
		item, err = s.restoreConfigRecovery(ctx, j)
		if err != nil {
			return item, err
		}
		j.Phase = "restoring"
		if err := s.saveConfigRecovery(ctx, j); err != nil {
			return item, err
		}
		item.Status, item.DeploymentTaskID = coreapp.InstanceUpdating, j.TaskID
		item, err = s.Instances.Update(ctx, item)
		if err != nil {
			return item, err
		}
		if _, err = s.Deployment.Start(ctx, actor, j.TaskID); err != nil {
			return s.markConfigRecovery(ctx, item)
		}
		return item, nil
	}
	if errors.Is(err, coredeployment.ErrTaskNotFound) && j.ReservedTask && j.Phase == "prepared" {
		restored, e := s.restoreConfigRecovery(ctx, j)
		if e != nil {
			return item, e
		}
		return restored, s.Vault.DeleteKey(ctx, item.ID, configRecoveryKey)
	}
	if err != nil {
		return s.markConfigRecovery(ctx, item)
	}
	switch task.Status {
	case coredeployment.Pending:
		// A task is recorded in the journal before it can be started. Pending
		// means a crash happened before the external write was accepted.
		s.cancelTask(ctx, actor, task.ID)
		task, err = s.Deployment.Get(ctx, actor, task.ID)
		if err != nil || task.Status != coredeployment.Cancelled {
			return s.markConfigRecovery(ctx, item)
		}
	case coredeployment.Completed:
		current, err := s.Instances.LoadConfig(ctx, item.ID)
		if err != nil {
			return item, err
		}
		wanted := j.Desired
		if j.Phase == "restoring" {
			wanted = j.PreviousConfig
		}
		if !reflect.DeepEqual(current.Values, wanted.Values) || !reflect.DeepEqual(current.SecretKeys, wanted.SecretKeys) {
			return s.markConfigRecovery(ctx, item)
		}
		if j.Phase != "restoring" {
			if !reflect.DeepEqual(item.Ports, j.DesiredPorts) || !reflect.DeepEqual(item.Volumes, j.DesiredVolumes) {
				return s.markConfigRecovery(ctx, item)
			}
			for key, value := range j.DesiredSecrets {
				stored, err := s.Vault.Get(ctx, item.ID, key)
				if err != nil || stored != value {
					return s.markConfigRecovery(ctx, item)
				}
			}
		}
		probe := item
		probe.Status = coreapp.InstanceRunning
		if _, err := s.verifyHealthForInstance(ctx, actor, probe); err != nil {
			return s.markConfigRecovery(ctx, item)
		}
		if j.Phase == "restoring" {
			item = j.Previous
		}
		item.Status = coreapp.InstanceRunning
		item.Health = coreapp.AppHealth{Status: "healthy"}
		item.UpdatedAt = s.now().UTC().Format(time.RFC3339Nano)
		item, err = s.Instances.Update(ctx, item)
		if err != nil {
			return item, err
		}
		return item, s.Vault.DeleteKey(ctx, item.ID, configRecoveryKey)
	case coredeployment.Failed, coredeployment.Cancelled:
		if len(task.AppliedSteps) > 0 && (task.RecoveryState == coredeployment.RecoveryFailed || task.RollbackAvailable) {
			return s.markConfigRecovery(ctx, item)
		}
	default:
		return item, nil
	}
	if j.Phase == "restoring" {
		return s.markConfigRecovery(ctx, item)
	}
	restored, err := s.restoreConfigRecovery(ctx, j)
	if err != nil {
		return item, err
	}
	if len(task.AppliedSteps) == 0 {
		return restored, s.Vault.DeleteKey(ctx, item.ID, configRecoveryKey)
	}
	if j.Previous.Status != coreapp.InstanceRunning {
		return s.markConfigRecovery(ctx, restored)
	}
	// Host rollback has finished. Reapply the saved configuration once to
	// restore its runtime, without racing the failed worker or retrying forever.
	j.Phase, j.TaskID = "restore_prepared", ""
	if _, ok := s.Deployment.(reservedConfigRuntime); ok {
		j.TaskID = uuid.NewString()
		j.ReservedTask = true
	} else {
		j.ReservedTask = false
	}
	if err := s.saveConfigRecovery(ctx, j); err != nil {
		return restored, err
	}
	template, err := s.GetTemplate(ctx, restored.TemplateID)
	if err != nil {
		return restored, err
	}
	version, ok := template.Version(restored.TemplateVersion)
	if !ok {
		return restored, coreapp.ErrInvalidConfiguration
	}
	recoveryTask, err := s.createConfigTask(ctx, actor, version.DeploymentID, j)
	if err != nil {
		return s.markConfigRecovery(ctx, restored)
	}
	j.Phase, j.TaskID = "restoring", recoveryTask.ID
	if err := s.saveConfigRecovery(ctx, j); err != nil {
		s.cancelTask(ctx, actor, recoveryTask.ID)
		return restored, err
	}
	restored.Status, restored.DeploymentTaskID = coreapp.InstanceUpdating, recoveryTask.ID
	if restored, err = s.Instances.Update(ctx, restored); err != nil {
		return item, err
	}
	if _, err = s.Deployment.Start(ctx, actor, recoveryTask.ID); err != nil {
		return s.markConfigRecovery(ctx, restored)
	}
	return restored, nil
}

func (s *Service) markConfigRecovery(ctx context.Context, item coreapp.AppInstance) (coreapp.AppInstance, error) {
	item.Status = coreapp.InstanceDegraded
	item.Health = coreapp.AppHealth{Status: "unhealthy", Reason: errConfigRecovery.Error()}
	updated, err := s.Instances.Update(ctx, item)
	return updated, err
}

func (s *Service) reconcileConfiguration(ctx context.Context, actor hosts.User, item coreapp.AppInstance) (coreapp.AppInstance, error) {
	if actor.Role != "admin" {
		return item, nil
	}
	j, err := s.loadConfigRecovery(ctx, item.ID)
	if err != nil {
		return item, err
	}
	if j == nil {
		return item, nil
	}
	release, err := s.acquireOperation(ctx, item.ID, "config-recover")
	if errors.Is(err, coreapp.ErrConflict) {
		return item, nil
	}
	if err != nil {
		return item, err
	}
	defer release()
	// Reload after taking the lease; a request may have finished meanwhile.
	j, err = s.loadConfigRecovery(ctx, item.ID)
	if err != nil || j == nil {
		return item, err
	}
	item, err = s.Instances.Get(ctx, item.ID)
	if err != nil {
		return item, err
	}
	bounded, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	item, err = s.reconcileConfigLocked(bounded, actor, item, j)
	if err != nil {
		return item, fmt.Errorf("configuration recovery pending: %w", errConfigRecovery)
	}
	return item, nil
}

func (s *Service) applyConfigurationUpdate(ctx context.Context, actor hosts.User, item coreapp.AppInstance, previous coreapp.AppConfiguration, previousSecrets map[string]string, public map[string]any, secrets map[string]string, ports []coreapp.PortBinding, volumes []coreapp.VolumeBinding, template coreapp.AppTemplate) (result coreapp.AppInstance, err error) {
	if s.Vault == nil {
		return item, coreapp.ErrUnsupported
	}
	desired := previous
	desired.Values = maps.Clone(previous.Values)
	if desired.Values == nil {
		desired.Values = map[string]any{}
	}
	desired.SecretKeys = append([]string(nil), previous.SecretKeys...)
	for key, value := range public {
		desired.Values[key] = value
	}
	var changed []string
	for key := range secrets {
		changed = append(changed, key)
		if !containsString(desired.SecretKeys, key) {
			desired.SecretKeys = append(desired.SecretKeys, key)
		}
	}
	sort.Strings(desired.SecretKeys)
	j := &configRecovery{ID: uuid.NewString(), UserID: actor.ID, Phase: "prepared", Previous: item, PreviousConfig: previous, PreviousSecrets: previousSecrets, ChangedSecrets: changed, Desired: desired, DesiredSecrets: secrets, DesiredPorts: ports, DesiredVolumes: volumes}
	if s.Applier == nil {
		if _, ok := s.Deployment.(reservedConfigRuntime); ok {
			j.TaskID = uuid.NewString()
			j.ReservedTask = true
		} else {
			j.Phase = "creating"
		}
	}
	if err := s.saveConfigRecovery(ctx, j); err != nil {
		return item, err
	}
	defer func() {
		if err == nil {
			return
		}
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second)
		defer cancel()
		if j.TaskID != "" {
			s.cancelTask(cleanup, actor, j.TaskID)
		}
		current, getErr := s.Instances.Get(cleanup, j.Previous.ID)
		if getErr == nil {
			_, getErr = s.reconcileConfigLocked(cleanup, actor, current, j)
		}
		if getErr != nil {
			if current.ID != "" {
				_, _ = s.markConfigRecovery(cleanup, current)
			}
			err = errors.Join(err, errConfigRecovery)
		}
	}()
	var task coredeployment.Task
	if s.Applier == nil {
		task, err = s.createConfigTask(ctx, actor, template.CurrentVersion().DeploymentID, j)
		if task.ID != "" {
			j.TaskID = task.ID
		}
		if err != nil {
			_ = s.saveConfigRecovery(context.WithoutCancel(ctx), j)
			return item, err
		}
		j.TaskID = task.ID
		if err = s.saveConfigRecovery(ctx, j); err != nil {
			s.cancelTask(ctx, actor, task.ID)
			return item, err
		}
	}
	for key, value := range secrets {
		if err = s.Vault.Put(ctx, item.ID, key, value); err != nil {
			return item, err
		}
	}
	if err = s.replaceConfiguration(ctx, item.ID, desired); err != nil {
		return item, err
	}
	item.Configuration, item.Ports, item.Volumes = desired, ports, volumes
	if s.Applier != nil {
		j.Phase = "external_apply"
		if err = s.saveConfigRecovery(ctx, j); err != nil {
			return item, err
		}
		task, err = s.Applier.ApplyConfiguration(ctx, actor, item, public, secrets)
		if err != nil {
			// An arbitrary adapter may have changed the host before returning
			// an error. Retain the journal unless it explicitly guarantees an
			// atomic, no-write failure; never invent a successful rollback.
			if policy, ok := s.Applier.(interface{ FailedConfigurationApplyIsAtomic() bool }); ok && policy.FailedConfigurationApplyIsAtomic() {
				j.Phase = "prepared"
			}
			return item, err
		}
		if task.ID == "" {
			return item, errConfigRecovery
		}
		j.TaskID = task.ID
	}
	j.Phase = "running"
	if err = s.saveConfigRecovery(ctx, j); err != nil {
		return item, err
	}
	item.Status, item.DeploymentTaskID, item.UpdatedAt = coreapp.InstanceUpdating, task.ID, s.now().UTC().Format(time.RFC3339Nano)
	item, err = s.Instances.Update(ctx, item)
	if err != nil {
		return item, err
	}
	_, err = s.Instances.AddDeployment(ctx, coreapp.AppDeployment{InstanceID: item.ID, TaskID: task.ID, Operation: "update_config", FromVersion: item.TemplateVersion, ToVersion: item.TemplateVersion, Status: string(task.Status), CreatedAt: item.UpdatedAt, UpdatedAt: item.UpdatedAt})
	if err != nil {
		return item, err
	}
	if s.Applier == nil {
		if _, err = s.Deployment.Start(ctx, actor, task.ID); err != nil {
			return item, err
		}
	}
	s.record(ctx, actor, "app.update_config", item.ID, item.HostID, "success")
	return item, nil
}

type reservedConfigRuntime interface {
	CreateApplicationReserved(context.Context, hosts.User, string, string, string, string, bool) (coredeployment.Task, error)
}

func (s *Service) createConfigTask(ctx context.Context, actor hosts.User, deploymentID string, j *configRecovery) (coredeployment.Task, error) {
	if runtime, ok := s.Deployment.(reservedConfigRuntime); ok && j.ReservedTask {
		return runtime.CreateApplicationReserved(ctx, actor, deploymentID, j.Previous.HostID, j.Previous.ID, j.TaskID, true)
	}
	return s.createDeploymentTask(ctx, actor, deploymentID, j.Previous.HostID, j.Previous.ID)
}
