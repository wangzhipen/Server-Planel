package monitoring

import (
	"context"
	"errors"
	"sync"

	coredeployment "github.com/dapenginfo/server-panel-v4/internal/deployment"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

var errMonitoringComponentDeploymentUnsupported = errors.New("monitoring component has no controlled deployment manifest")

// DeploymentEngine is the narrow part of the existing Deployment Service used
// by monitoring. Monitoring must not gain a second task executor or run shell
// commands from an HTTP handler.
type DeploymentEngine interface {
	Create(context.Context, hosts.User, string, string, bool) (coredeployment.Task, error)
	Start(context.Context, hosts.User, string) (coredeployment.Task, error)
	Get(context.Context, hosts.User, string) (coredeployment.Task, error)
	Cancel(context.Context, hosts.User, string) (coredeployment.Task, error)
	Rollback(context.Context, hosts.User, string, bool) (coredeployment.Task, error)
}

// DeploymentEngineRunner translates the monitoring component lifecycle into
// existing durable deployment tasks. It intentionally supports only manifests
// that are present in the deployment catalog.
type DeploymentEngineRunner struct {
	Engine DeploymentEngine
	mu     sync.Mutex
	tasks  map[string]string
}

func NewDeploymentEngineRunner(engine DeploymentEngine) *DeploymentEngineRunner {
	return &DeploymentEngineRunner{Engine: engine, tasks: map[string]string{}}
}

func monitoringManifestID(component Component) (string, error) {
	switch component {
	case ComponentNodeExporter:
		return "monitoring-node-exporter", nil
	default:
		return "", errMonitoringComponentDeploymentUnsupported
	}
}

func monitoringTaskKey(hostID string, component Component) string {
	return hostID + ":" + string(component)
}

func (r *DeploymentEngineRunner) StartMonitoring(ctx context.Context, actor hosts.User, host hosts.Host, component Component) (string, error) {
	if r == nil || r.Engine == nil {
		return "", errors.New("monitoring deployment engine is unavailable")
	}
	manifestID, err := monitoringManifestID(component)
	if err != nil {
		return "", err
	}
	task, err := r.Engine.Create(ctx, actor, manifestID, host.ID, true)
	if err != nil {
		return "", err
	}
	if _, err = r.Engine.Start(ctx, actor, task.ID); err != nil {
		return "", err
	}
	r.mu.Lock()
	if r.tasks == nil {
		r.tasks = map[string]string{}
	}
	r.tasks[monitoringTaskKey(host.ID, component)] = task.ID
	r.mu.Unlock()
	return task.ID, nil
}

func (r *DeploymentEngineRunner) StopMonitoring(ctx context.Context, actor hosts.User, host hosts.Host, component Component) error {
	if r == nil || r.Engine == nil {
		return errors.New("monitoring deployment engine is unavailable")
	}
	r.mu.Lock()
	taskID := r.tasks[monitoringTaskKey(host.ID, component)]
	r.mu.Unlock()
	if taskID == "" {
		return nil
	}
	task, err := r.Engine.Get(ctx, actor, taskID)
	if err != nil {
		return err
	}
	switch task.Status {
	case coredeployment.Pending, coredeployment.Checking, coredeployment.Installing, coredeployment.Deploying, coredeployment.HealthCheck:
		_, err = r.Engine.Cancel(ctx, actor, taskID)
	case coredeployment.Completed, coredeployment.Failed:
		_, err = r.Engine.Rollback(ctx, actor, taskID, true)
	}
	if err == nil {
		r.mu.Lock()
		delete(r.tasks, monitoringTaskKey(host.ID, component))
		r.mu.Unlock()
	}
	return err
}
