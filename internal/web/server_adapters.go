package web

import (
	"context"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	deploymentruntime "github.com/dapenginfo/server-panel-v4/internal/deployment"
	dockerservice "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/recovery"
	agentv8service "github.com/dapenginfo/server-panel-v4/internal/service/agent"
	appcenterv8service "github.com/dapenginfo/server-panel-v4/internal/service/appcenter"
	dockerv8service "github.com/dapenginfo/server-panel-v4/internal/service/docker"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

type appCenterDockerAdapter struct{ service *dockerv8service.Service }

type appCenterDataAdapter struct {
	workspace interface {
		RemoveTree(context.Context, hosts.User, string, string) error
		Mkdir(context.Context, hosts.User, string, string) error
		ManagedRoots(context.Context, hosts.User, string) (deploymentruntime.HostManagedRoots, error)
	}
	// recovery moves the data into the recycle bin instead (LA7).
	recovery *recovery.Service
}

func (a *appCenterDataAdapter) RemoveData(ctx context.Context, actor hosts.User, hostID, path string) error {
	if a == nil || a.workspace == nil {
		return deploymentruntime.ErrExecutorUnavailable
	}
	if a.recovery != nil {
		if handled, err := trashAppData(ctx, a.recovery, actor, hostID, path); handled || err != nil {
			return err
		}
	}
	return a.workspace.RemoveTree(ctx, actor, hostID, path)
}

func (a *appCenterDataAdapter) EnsureDirectory(ctx context.Context, actor hosts.User, hostID, path string) error {
	if a == nil || a.workspace == nil {
		return deploymentruntime.ErrExecutorUnavailable
	}
	return a.workspace.Mkdir(ctx, actor, hostID, path)
}

func (a *appCenterDataAdapter) ManagedRoots(ctx context.Context, actor hosts.User, hostID string) (deploymentruntime.HostManagedRoots, error) {
	if a == nil || a.workspace == nil {
		return deploymentruntime.HostManagedRoots{}, deploymentruntime.ErrExecutorUnavailable
	}
	return a.workspace.ManagedRoots(ctx, actor, hostID)
}

func (a *appCenterDockerAdapter) Snapshot(ctx context.Context, actor hosts.User, hostID string) (appcenterv8service.DockerSnapshot, error) {
	if a == nil || a.service == nil {
		return appcenterv8service.DockerSnapshot{}, dockerservice.ErrUnavailable
	}
	snapshot, err := a.service.Snapshot(ctx, actor, hostID)
	if err != nil {
		return appcenterv8service.DockerSnapshot{}, err
	}
	result := appcenterv8service.DockerSnapshot{Containers: make([]appcenterv8service.DockerContainer, 0, len(snapshot.Containers))}
	for _, container := range snapshot.Containers {
		result.Containers = append(result.Containers, appcenterv8service.DockerContainer{Name: container.Name, Ports: container.Ports})
	}
	return result, nil
}

func (a *appCenterDockerAdapter) Logs(ctx context.Context, actor hosts.User, hostID, containerID string, tail int) ([]string, error) {
	if a == nil || a.service == nil {
		return nil, dockerservice.ErrUnavailable
	}
	return a.service.Logs(ctx, actor, hostID, containerID, tail)
}

func (a *appCenterDockerAdapter) Action(ctx context.Context, actor hosts.User, hostID string, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	if a == nil || a.service == nil {
		return protocol.DockerResponse{}, dockerservice.ErrUnavailable
	}
	return a.service.Action(ctx, actor, hostID, request)
}

func appCenterTask(task taskcenter.Task) appcenterv8service.DockerMutationTask {
	return appcenterv8service.DockerMutationTask{
		ID: task.ID, UserID: task.UserID, HostID: task.HostID,
		Source: string(task.Source), Status: string(task.Status), Error: task.ErrorMessage,
	}
}

func (a *appCenterDockerAdapter) SubmitDockerMutation(ctx context.Context, actor hosts.User, hostID string, request protocol.DockerRequest, accepted func(appcenterv8service.DockerMutationTask) error) (appcenterv8service.DockerMutationTask, error) {
	if a == nil || a.service == nil {
		return appcenterv8service.DockerMutationTask{}, dockerservice.ErrUnavailable
	}
	task, err := a.service.SubmitMutationWithAccepted(ctx, actor, hostID, request, func(task taskcenter.Task) error {
		if accepted == nil {
			return nil
		}
		return accepted(appCenterTask(task))
	})
	return appCenterTask(task), err
}

func (a *appCenterDockerAdapter) GetDockerTask(ctx context.Context, actor hosts.User, id string) (appcenterv8service.DockerMutationTask, error) {
	if a == nil || a.service == nil {
		return appcenterv8service.DockerMutationTask{}, dockerservice.ErrUnavailable
	}
	task, err := a.service.GetTask(ctx, actor, id)
	if err != nil {
		return appcenterv8service.DockerMutationTask{}, err
	}
	return appCenterTask(task), nil
}

func newAgentCapabilitiesService(services Services) *agentv8service.Service {
	directCapabilities := directCapabilityNames(services)
	var agents agentv8service.AgentReader
	if services.Agents != nil {
		agents = services.Agents
	}
	var inventoryReader agentv8service.InventoryReader
	if services.Inventory != nil {
		inventoryReader = services.Inventory
	}
	var softwareReader agentv8service.SoftwareInventoryReader
	if services.Software != nil {
		softwareReader = services.Software
	}
	var auditRecorder audit.Recorder
	if services.Audit != nil {
		auditRecorder = services.Audit
	}
	return agentv8service.NewService(services.Hosts, agents, inventoryReader, agentv8service.Options{
		Operations: services.Operations, Monitor: services.Monitor, Software: softwareReader,
		Audit: auditRecorder, DirectCapabilities: directCapabilities, DirectFileAccess: services.DirectFileAccess,
	})
}

// directCapabilityNames reports which structured V8 subsystems are wired into
// this server process. Per-host authorization and live connection errors are
// still enforced by those services when an operation runs; a capability must
// not be hidden merely because its executor is not an Operations service.
func directCapabilityNames(services Services) []string {
	capabilities := make([]string, 0, 10)
	if services.Monitor != nil {
		capabilities = append(capabilities, "monitoring")
	}
	if services.Terminal != nil {
		capabilities = append(capabilities, "terminal")
	}
	if services.Software != nil {
		capabilities = append(capabilities, "software")
	}
	if services.Operations != nil {
		capabilities = append(capabilities, "services", "processes", "ports", "network", "cron", "websites", "databases")
	}
	return capabilities
}

