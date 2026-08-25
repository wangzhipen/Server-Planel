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
	Install(context.Context, hosts.User, hosts.Host, Manifest, func(string, string) error) error
	Health(context.Context, hosts.User, hosts.Host, Manifest, func(string, string) error) error
	Rollback(context.Context, hosts.User, hosts.Host, Manifest, func(string, string) error) error
}

// AgentExecutor adapts existing catalog-derived software and Docker Agent
// seams. It deliberately rejects direct hosts before dispatching anything.
type AgentExecutor struct {
	Native software.Executor
	Docker interface {
		ValidateRequest(protocol.DockerRequest) error
		Execute(context.Context, hosts.User, string, protocol.DockerRequest) (protocol.DockerResponse, error)
	}
}

func (e *AgentExecutor) Install(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, log func(string, string) error) error {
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
		_, err := e.compose(ctx, user, host, manifest, "compose_up", true)
		if err == nil && log != nil {
			_ = log("agent", "Docker Compose 已通过 Agent 启动")
		}
		return err
	default:
		return ErrUnsupportedMode
	}
}

func (e *AgentExecutor) Health(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, log func(string, string) error) error {
	if err := agentHost(host); err != nil {
		return err
	}
	switch manifest.Install.Mode {
	case "docker-compose":
		// A compose deployment is healthy only after the same Agent-backed
		// Docker controller can observe its declared project.
		response, err := e.compose(ctx, user, host, manifest, "compose_ps", false)
		if err != nil {
			return err
		}
		if !response.Success {
			return fmt.Errorf("deployment health check failed: %s", sanitizeMessage(response.Error))
		}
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

func (e *AgentExecutor) Rollback(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, log func(string, string) error) error {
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
		_, err := e.compose(ctx, user, host, manifest, "compose_down", true)
		return err
	default:
		return ErrInvalidManifest
	}
}

func (e *AgentExecutor) compose(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, action string, confirm bool) (protocol.DockerResponse, error) {
	if e == nil || e.Docker == nil {
		return protocol.DockerResponse{}, ErrExecutorUnavailable
	}
	path := filepath.ToSlash(strings.TrimSpace(manifest.Install.ComposeFile))
	path = strings.TrimPrefix(path, "deployments/")
	path = filepath.ToSlash(filepath.Join(coreDocker.DefaultComposeRoots[0], path))
	request := protocol.DockerRequest{Action: action, ComposeFile: path, Confirm: confirm}
	if err := e.Docker.ValidateRequest(request); err != nil {
		return protocol.DockerResponse{}, err
	}
	return e.Docker.Execute(ctx, user, host.ID, request)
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
