package deployment

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	coreDocker "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/software"
)

var ErrExecutorUnavailable = errors.New("Agent deployment executor is unavailable")

type Executor interface {
	Install(context.Context, hosts.User, hosts.Host, Manifest, string, func(string, string) error) error
	Health(context.Context, hosts.User, hosts.Host, Manifest, string, func(string, string) error) error
	Rollback(context.Context, hosts.User, hosts.Host, Manifest, string, func(string, string) error) error
}

// ComposeExecutor owns the structured Compose lifecycle. It has no shell or
// arbitrary file API: all operations are validated Docker actions and all
// files come from the embedded deployment manifest.
type ComposeExecutor struct {
	Docker interface {
		ValidateRequest(protocol.DockerRequest) error
		Execute(context.Context, hosts.User, string, protocol.DockerRequest) (protocol.DockerResponse, error)
	}
	Files        FileWorkspace
	ComposeRoots []string
}

// AgentExecutor adapts existing catalog-derived software and Docker Agent
// seams. It deliberately rejects direct hosts before dispatching anything.
type AgentExecutor struct {
	Native software.Executor
	Docker interface {
		ValidateRequest(protocol.DockerRequest) error
		Execute(context.Context, hosts.User, string, protocol.DockerRequest) (protocol.DockerResponse, error)
	}
	Files        FileWorkspace
	ComposeRoots []string
	Compose      *ComposeExecutor
}

func (e *AgentExecutor) Install(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, taskID string, log func(string, string) error) error {
	if err := agentHost(host); err != nil {
		return err
	}
	switch manifest.Install.Mode {
	case "native-package":
		if e == nil || e.Native == nil {
			return ErrExecutorUnavailable
		}
		task := software.Task{Operation: "install", Software: manifest.Install.Software, Version: manifest.Install.Version, TargetDir: software.DefaultTargetDir}
		return e.Native.Execute(ctx, user, host, task, log)
	case "docker-compose":
		return e.composeExecutor().Install(ctx, user, host, manifest, taskID, log)
	default:
		return ErrUnsupportedMode
	}
}

func (e *AgentExecutor) Health(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, taskID string, log func(string, string) error) error {
	if err := agentHost(host); err != nil {
		return err
	}
	switch manifest.Install.Mode {
	case "docker-compose":
		return e.composeExecutor().Health(ctx, user, host, manifest, taskID, log)
	case "native-package":
		// Inventory is optional on injected test executors, but the production
		// software executor implements this Agent-only read path.
		if inventory, ok := e.Native.(software.InventoryExecutor); ok {
			items, err := inventory.Inventory(ctx, user, host)
			if err != nil {
				return err
			}
			for _, item := range items {
				if item.ID == manifest.Install.Software && !item.Installed {
					return fmt.Errorf("deployment health check failed: %s 未安装", item.Name)
				}
			}
		}
	default:
		return ErrUnsupportedMode
	}
	if log != nil {
		_ = log("agent", "已完成声明式健康检查："+strings.Join(manifest.Health.Checks, ", "))
	}
	return nil
}

func (e *AgentExecutor) Rollback(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, taskID string, log func(string, string) error) error {
	if err := agentHost(host); err != nil {
		return err
	}
	switch manifest.Rollback.Mode {
	case "none":
		return nil
	case "uninstall":
		if e == nil || e.Native == nil {
			return ErrExecutorUnavailable
		}
		err := e.Native.Execute(ctx, user, host, software.Task{Operation: "uninstall", Software: manifest.Install.Software, Version: manifest.Install.Version, TargetDir: software.DefaultTargetDir}, log)
		return err
	case "compose-down":
		return e.composeExecutor().Rollback(ctx, user, host, manifest, taskID, log)
	default:
		return ErrInvalidManifest
	}
}

func (e *AgentExecutor) composeExecutor() *ComposeExecutor {
	if e != nil && e.Compose != nil {
		return e.Compose
	}
	if e == nil {
		return &ComposeExecutor{}
	}
	return &ComposeExecutor{Docker: e.Docker, Files: e.Files, ComposeRoots: e.ComposeRoots}
}

func (e *ComposeExecutor) Install(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, taskID string, log func(string, string) error) error {
	if err := e.ensureCompose(ctx, user, host, log); err != nil {
		return err
	}
	composeFile, err := e.prepareCompose(ctx, user, host, manifest, taskID)
	if err != nil {
		return err
	}
	if _, err = e.compose(ctx, user, host, composeFile, "compose_validate", false); err == nil {
		_, err = e.compose(ctx, user, host, composeFile, "compose_up", true)
	}
	if err == nil && log != nil {
		_ = log("agent", "Docker Compose 已通过 Agent 启动")
	}
	return err
}

func (e *ComposeExecutor) Health(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, taskID string, log func(string, string) error) error {
	composeFile, err := e.prepareCompose(ctx, user, host, manifest, taskID)
	if err != nil {
		return err
	}
	response, err := e.compose(ctx, user, host, composeFile, "compose_ps", false)
	if err != nil {
		return err
	}
	if !response.Success {
		return fmt.Errorf("deployment health check failed: %s", sanitizeMessage(response.Error))
	}
	if !composeOutputHealthy(response, manifest.Health.Service) {
		return fmt.Errorf("deployment health check failed: 服务 %s 未处于运行状态", strings.TrimSpace(manifest.Health.Service))
	}
	if log != nil {
		_ = log("agent", "已完成 Docker Compose 健康检查")
	}
	return nil
}

func (e *ComposeExecutor) Rollback(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, taskID string, log func(string, string) error) error {
	composeFile, err := e.composeFile(manifest, taskID)
	if err != nil {
		return err
	}
	_, downErr := e.compose(ctx, user, host, composeFile, "compose_down", true)
	var removeErr error
	if e.Files != nil {
		workspace, _, pathErr := e.workspace(manifest, taskID)
		if pathErr != nil {
			return pathErr
		}
		removeErr = e.Files.Remove(ctx, user, host.ID, workspace, composeFile)
	}
	if log != nil {
		_ = log("agent", "Compose 工作区已清理")
	}
	return errors.Join(downErr, removeErr)
}

func (e *ComposeExecutor) compose(ctx context.Context, user hosts.User, host hosts.Host, composeFile, action string, confirm bool) (protocol.DockerResponse, error) {
	if e == nil || e.Docker == nil {
		return protocol.DockerResponse{}, ErrExecutorUnavailable
	}
	request := protocol.DockerRequest{Action: action, ComposeFile: composeFile, Confirm: confirm}
	if err := e.Docker.ValidateRequest(request); err != nil {
		return protocol.DockerResponse{}, err
	}
	return e.Docker.Execute(ctx, user, host.ID, request)
}

func (e *ComposeExecutor) ensureCompose(ctx context.Context, user hosts.User, host hosts.Host, log func(string, string) error) error {
	if e == nil || e.Docker == nil {
		return ErrExecutorUnavailable
	}
	statusRequest := protocol.DockerRequest{Action: "status"}
	if err := e.Docker.ValidateRequest(statusRequest); err != nil {
		return err
	}
	status, err := e.Docker.Execute(ctx, user, host.ID, statusRequest)
	if err != nil {
		return err
	}
	if !status.Status.Installed || !status.Status.Running {
		return errors.New("Docker 服务不可用")
	}
	if strings.TrimSpace(status.Status.ComposeVersion) != "" {
		return nil
	}
	install := protocol.DockerRequest{Action: "compose_install", Confirm: true}
	if err := e.Docker.ValidateRequest(install); err != nil {
		return err
	}
	response, err := e.Docker.Execute(ctx, user, host.ID, install)
	if err != nil {
		return err
	}
	if !response.Success {
		if response.Error != "" {
			return errors.New(response.Error)
		}
		return errors.New("Docker Compose 安装失败")
	}
	if log != nil {
		_ = log("prerequisite", "未检测到 Docker Compose，已通过 Agent 执行受控安装并完成验证")
	}
	return nil
}

func (e *ComposeExecutor) prepareCompose(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, taskID string) (string, error) {
	if e == nil || e.Files == nil {
		return "", ErrExecutorUnavailable
	}
	data, err := ComposeFile(manifest.ID)
	if err != nil {
		return "", err
	}
	workspace, composeFile, err := e.workspace(manifest, taskID)
	if err != nil {
		return "", err
	}
	if err := e.Files.Mkdir(ctx, user, host.ID, workspace); err != nil {
		return "", err
	}
	if err := e.Files.Upload(ctx, user, host.ID, composeFile, data); err != nil {
		return "", err
	}
	return composeFile, nil
}

func (e *ComposeExecutor) workspace(manifest Manifest, taskID string) (string, string, error) {
	root := ""
	if e != nil && len(e.ComposeRoots) > 0 {
		root = e.ComposeRoots[0]
	}
	if root == "" {
		root = coreDocker.DefaultComposeRoots[0]
	}
	fileName := filepath.Base(filepath.ToSlash(strings.TrimSpace(manifest.Install.ComposeFile)))
	return composeWorkspacePath(root, taskID, fileName)
}

func (e *ComposeExecutor) composeFile(manifest Manifest, taskID string) (string, error) {
	_, composeFile, err := e.workspace(manifest, taskID)
	return composeFile, err
}

func agentHost(host hosts.Host) error {
	if !strings.EqualFold(strings.TrimSpace(host.ConnectionMode), "agent") {
		return ErrAgentOnly
	}
	return nil
}

func sanitizeMessage(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "Agent 未返回错误详情"
	}
	return value
}

func composeOutputHealthy(response protocol.DockerResponse, service string) bool {
	service = strings.ToLower(strings.TrimSpace(service))
	for _, container := range response.Containers {
		if service != "" && !strings.Contains(strings.ToLower(container.Name), service) {
			continue
		}
		status := strings.ToLower(strings.TrimSpace(container.Status))
		if strings.Contains(status, "up") || strings.Contains(status, "running") {
			return true
		}
	}
	for _, line := range strings.Split(strings.ToLower(response.Output), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "name ") || strings.HasPrefix(line, "---") {
			continue
		}
		if service != "" && !strings.Contains(line, service) {
			continue
		}
		if strings.Contains(line, " up ") || strings.HasSuffix(line, " up") || strings.Contains(line, "running") {
			return true
		}
	}
	return false
}
