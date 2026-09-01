package monitoring

import (
	"context"
	"testing"

	coredeployment "github.com/dapenginfo/server-panel-v4/internal/deployment"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type deploymentEngineStub struct {
	task       coredeployment.Task
	created    []string
	started    []string
	cancelled  []string
	rolledBack []string
}

func (s *deploymentEngineStub) Create(_ context.Context, _ hosts.User, deploymentID, hostID string, confirm bool) (coredeployment.Task, error) {
	if !confirm {
		return coredeployment.Task{}, coredeployment.ErrConfirmation
	}
	s.created = append(s.created, deploymentID+":"+hostID)
	s.task = coredeployment.Task{ID: "deployment-task-1", HostID: hostID, DeploymentID: deploymentID, Status: coredeployment.Pending}
	return s.task, nil
}
func (s *deploymentEngineStub) Start(_ context.Context, _ hosts.User, id string) (coredeployment.Task, error) {
	s.started = append(s.started, id)
	s.task.Status = coredeployment.Installing
	return s.task, nil
}
func (s *deploymentEngineStub) Get(_ context.Context, _ hosts.User, _ string) (coredeployment.Task, error) {
	return s.task, nil
}
func (s *deploymentEngineStub) Cancel(_ context.Context, _ hosts.User, id string) (coredeployment.Task, error) {
	s.cancelled = append(s.cancelled, id)
	s.task.Status = coredeployment.Cancelled
	return s.task, nil
}
func (s *deploymentEngineStub) Rollback(_ context.Context, _ hosts.User, id string, _ bool) (coredeployment.Task, error) {
	s.rolledBack = append(s.rolledBack, id)
	s.task.Status = coredeployment.Failed
	return s.task, nil
}

func TestDeploymentEngineRunnerUsesDurableTaskLifecycle(t *testing.T) {
	engine := &deploymentEngineStub{}
	runner := NewDeploymentEngineRunner(engine)
	host := hosts.Host{ID: "host-1", Name: "web"}
	actor := hosts.User{ID: "admin", Role: "admin"}
	taskID, err := runner.StartMonitoring(context.Background(), actor, host, ComponentNodeExporter)
	if err != nil || taskID != "deployment-task-1" {
		t.Fatalf("start task = %q, %v", taskID, err)
	}
	if len(engine.created) != 1 || engine.created[0] != "monitoring-node-exporter:host-1" || len(engine.started) != 1 {
		t.Fatalf("deployment calls = %#v started=%#v", engine.created, engine.started)
	}
	if err = runner.StopMonitoring(context.Background(), actor, host, ComponentNodeExporter); err != nil {
		t.Fatal(err)
	}
	if len(engine.cancelled) != 1 || engine.cancelled[0] != taskID {
		t.Fatalf("cancel calls = %#v", engine.cancelled)
	}
}

func TestMonitoringNodeExporterManifestIsCataloguedAndValidated(t *testing.T) {
	manifest, ok := coredeployment.Find("monitoring-node-exporter")
	if !ok {
		t.Fatal("monitoring node exporter manifest is missing from deployment catalog")
	}
	if manifest.Install.Mode != "native-package" || manifest.Install.Software != "node_exporter" || manifest.Rollback.Mode != "uninstall" {
		t.Fatalf("monitoring manifest = %#v", manifest)
	}
}
