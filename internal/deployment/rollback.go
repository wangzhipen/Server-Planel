package deployment

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/operations"
	"github.com/dapenginfo/server-panel-v4/internal/software"
)

var ErrRollbackStateUnknown = errors.New("rollback source state is unknown; refusing destructive cleanup")

// NativePackageRollbackExecutor only removes a package when the pre-state
// proves that this deployment installed it. Existing packages are preserved.
type NativePackageRollbackExecutor struct {
	Native software.Executor
}

func (e *NativePackageRollbackExecutor) Execute(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, state PackageState, log func(string, string) error) error {
	if !state.Known {
		return ErrRollbackStateUnknown
	}
	if state.Existed {
		if log != nil {
			_ = log("rollback", "原有软件包已存在，跳过卸载："+strings.TrimSpace(manifest.Install.Software))
		}
		return nil
	}
	if e == nil || e.Native == nil {
		return ErrExecutorUnavailable
	}
	err := e.Native.Execute(ctx, user, host, software.Task{Operation: "uninstall", Software: manifest.Install.Software, Version: manifest.Install.Version, TargetDir: software.DefaultTargetDir}, log)
	return err
}

// ServiceRollbackExecutor restores only the service state captured before the
// deployment. It never treats an unknown state as stopped or disabled.
type ServiceRollbackExecutor struct {
	Operations interface {
		Run(context.Context, hosts.User, string, protocol.OperationRequest) (operations.Result, error)
	}
}

func (e *ServiceRollbackExecutor) Execute(ctx context.Context, user hosts.User, host hosts.Host, step RollbackStep, state ServiceState, log func(string, string) error) error {
	if !state.Known {
		return ErrRollbackStateUnknown
	}
	if !state.Existed {
		if log != nil {
			_ = log("rollback", "原服务不存在，跳过服务状态恢复")
		}
		return nil
	}
	if e == nil || e.Operations == nil {
		return ErrExecutorUnavailable
	}
	service := strings.TrimSpace(step.Target)
	if service == "" {
		return ErrInvalidManifest
	}
	var restoreErrs []error
	action := "stop"
	if state.Running {
		action = "start"
	}
	if _, err := e.Operations.Run(ctx, user, host.ID, operationsRequest(action, service)); err != nil {
		restoreErrs = append(restoreErrs, err)
	}
	action = "disable"
	if state.Enabled {
		action = "enable"
	}
	if _, err := e.Operations.Run(ctx, user, host.ID, operationsRequest(action, service)); err != nil {
		restoreErrs = append(restoreErrs, err)
	}
	if len(restoreErrs) > 0 {
		return errors.Join(restoreErrs...)
	}
	if log != nil {
		_ = log("rollback", "服务已恢复到部署前状态："+service)
	}
	return nil
}

func operationsRequest(action, service string) protocol.OperationRequest {
	return protocol.OperationRequest{Area: "services", Action: action, Name: service, Confirm: true}
}

// ComposeRollbackExecutor handles only Compose rollback steps. Existing
// Compose workspaces are protected by pre-state and are not torn down by a
// task that cannot prove it created them.
type ComposeRollbackExecutor struct {
	Compose *ComposeExecutor
}

func (e *ComposeRollbackExecutor) Execute(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, taskID string, state ComposeState, step RollbackStep, log func(string, string) error) error {
	if step.Type == "managed_project_saved" || step.Action == "managed_project_down" {
		if !state.Known {
			return ErrRollbackStateUnknown
		}
		if state.Existed {
			if log != nil {
				_ = log("rollback", "原 managed project 已存在，跳过清理")
			}
			return nil
		}
		if e == nil || e.Compose == nil {
			return ErrExecutorUnavailable
		}
		return e.Compose.Rollback(ctx, user, host, manifest, taskID, log)
	}
	if step.Action == "compose_uninstall_if_new" {
		if state.Installed {
			if log != nil {
				_ = log("rollback", "原有 Docker Compose 已存在，跳过卸载")
			}
			return nil
		}
		if e == nil || e.Compose == nil {
			return ErrExecutorUnavailable
		}
		response, err := e.Compose.compose(ctx, user, host, "", "compose_uninstall", true)
		if err != nil {
			return err
		}
		if !response.Success {
			return errors.New(sanitizeMessage(response.Error))
		}
		if log != nil {
			_ = log("rollback", "本任务安装的 Docker Compose 已卸载")
		}
		return nil
	}
	if !state.Known {
		return ErrRollbackStateUnknown
	}
	if state.Existed {
		if log != nil {
			_ = log("rollback", "原有 Compose 工作区已存在，跳过销毁")
		}
		return nil
	}
	if e == nil || e.Compose == nil {
		return ErrExecutorUnavailable
	}
	composeFile, err := e.Compose.composeFileForHost(ctx, user, host, manifest, taskID)
	if err != nil {
		return err
	}
	response, err := e.Compose.compose(ctx, user, host, composeFile, "compose_down", true)
	if err != nil {
		return err
	}
	if !response.Success {
		return errors.New(sanitizeMessage(response.Error))
	}
	if log != nil {
		_ = log("rollback", "Compose 服务已停止")
	}
	return nil
}

// FileRollbackExecutor removes only the task-scoped workspace created by this
// deployment. The path is derived from the manifest and task ID, not supplied
// by the browser.
type FileRollbackExecutor struct {
	Files        FileWorkspace
	ComposeRoots []string
}

func (e *FileRollbackExecutor) Execute(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, taskID string, state ComposeState, step RollbackStep) error {
	if !state.Known {
		return ErrRollbackStateUnknown
	}
	if e == nil || e.Files == nil {
		return ErrExecutorUnavailable
	}
	workspace, composeFile, err := (&ComposeExecutor{Files: e.Files, ComposeRoots: e.ComposeRoots}).workspaceForHost(ctx, user, host, manifest, taskID)
	if err != nil {
		return err
	}
	switch step.Action {
	case "remove_file":
		if state.Existed {
			return nil
		}
		remover, ok := e.Files.(FileOnlyRemover)
		if !ok {
			return ErrExecutorUnavailable
		}
		return remover.RemoveFile(ctx, user, host.ID, composeFile)
	case "remove_workspace":
		if state.WorkspaceExisted {
			return nil
		}
		if remover, ok := e.Files.(DirectoryOnlyRemover); ok {
			return remover.RemoveDirectory(ctx, user, host.ID, workspace)
		}
		return e.Files.Remove(ctx, user, host.ID, workspace, composeFile)
	default:
		return ErrInvalidManifest
	}
}

func rollbackStepFor(applied AppliedStep, planned []RollbackStep) (int, bool) {
	for index, step := range planned {
		if step.Type == applied.Type {
			return index, true
		}
		if applied.Type == "service_state" && step.Executor == "service" {
			return index, true
		}
	}
	return -1, false
}

func rollbackStepResult(step RollbackStep, err error) RollbackStep {
	if err != nil {
		step.Status = StepFailed
		step.Result = sanitizeMessage(err.Error())
		return step
	}
	step.Status = StepSucceeded
	step.Result = "rollback completed"
	return step
}

func skippedRollbackStep(step RollbackStep) RollbackStep {
	step.Status = StepSkipped
	step.Result = "no corresponding applied step"
	return step
}

func validateRollbackStep(step RollbackStep) error {
	if strings.TrimSpace(step.ID) == "" || strings.TrimSpace(step.Executor) == "" || strings.TrimSpace(step.Action) == "" {
		return fmt.Errorf("invalid rollback step")
	}
	switch step.Executor {
	case "native-package", "service", "compose", "file":
		return nil
	default:
		return fmt.Errorf("unsupported rollback executor: %s", step.Executor)
	}
}
