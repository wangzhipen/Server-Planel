package deployment

import (
	"context"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type composeDockerFake struct {
	requests         []protocol.DockerRequest
	composeAvailable bool
	failAction       string
	composeOutput    string
	healthFailures   int
	healthCalls      int
}

func (f *composeDockerFake) ValidateRequest(request protocol.DockerRequest) error {
	_ = request
	return nil
}

func (f *composeDockerFake) Execute(_ context.Context, _ hosts.User, _ string, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	f.requests = append(f.requests, request)
	if request.Action == f.failAction {
		return protocol.DockerResponse{}, ErrExecutorUnavailable
	}
	if request.Action == "status" {
		composeVersion := ""
		if f.composeAvailable {
			composeVersion = "docker-compose 1.29.2"
		}
		return protocol.DockerResponse{Success: true, Status: protocol.DockerStatus{Installed: true, Running: true, ComposeVersion: composeVersion}}, nil
	}
	if request.Action == "compose_install" {
		f.composeAvailable = true
		return protocol.DockerResponse{Success: true}, nil
	}
	if request.Action == "compose_uninstall" {
		f.composeAvailable = false
		return protocol.DockerResponse{Success: true}, nil
	}
	if request.Action == "compose_ps" {
		output := f.composeOutput
		if output == "" {
			output = "Name Command State Ports\ncompose-demo_1 nginx Up 0.0.0.0:8088->80/tcp"
		}
		return protocol.DockerResponse{Success: true, Output: output}, nil
	}
	if request.Action == "health_http" || request.Action == "health_tcp" {
		f.healthCalls++
		if f.healthCalls <= f.healthFailures {
			return protocol.DockerResponse{Error: "health probe failed"}, nil
		}
		return protocol.DockerResponse{Success: true, StatusCode: request.ExpectedStatus}, nil
	}
	return protocol.DockerResponse{Success: true, Output: request.Action}, nil
}

type composeFilesFake struct {
	mkdir, upload, remove, removeFile, removeDirectory []string
}

func (f *composeFilesFake) Mkdir(_ context.Context, _ hosts.User, _ string, path string) error {
	f.mkdir = append(f.mkdir, path)
	return nil
}

func (f *composeFilesFake) Upload(_ context.Context, _ hosts.User, _ string, path string, data []byte) error {
	if len(data) == 0 {
		return ErrInvalidManifest
	}
	f.upload = append(f.upload, path)
	return nil
}

func (f *composeFilesFake) Remove(_ context.Context, _ hosts.User, _ string, workspace, composeFile string) error {
	f.remove = append(f.remove, workspace, composeFile)
	return nil
}

func (f *composeFilesFake) RemoveFile(_ context.Context, _ hosts.User, _ string, composeFile string) error {
	f.removeFile = append(f.removeFile, composeFile)
	return nil
}

func (f *composeFilesFake) RemoveDirectory(_ context.Context, _ hosts.User, _ string, workspace string) error {
	f.removeDirectory = append(f.removeDirectory, workspace)
	return nil
}

func TestAgentExecutorUsesTaskScopedComposeLifecycle(t *testing.T) {
	manifest, ok := Find("compose-demo-agent")
	if !ok {
		t.Fatal("compose manifest is missing")
	}
	if data, err := ComposeFile(manifest.ID); err != nil || len(data) == 0 {
		t.Fatalf("ComposeFile() error=%v bytes=%d manifest=%+v", err, len(data), manifest)
	}
	docker := &composeDockerFake{composeAvailable: true}
	files := &composeFilesFake{}
	executor := &AgentExecutor{Docker: docker, Files: files, ComposeRoots: []string{"/opt/server-panel/compose"}}
	user := hosts.User{ID: "admin", Role: "admin"}
	host := hosts.Host{ID: "host-1", ConnectionMode: "agent"}
	if err := executor.Install(context.Background(), user, host, manifest, "task-1", nil); err != nil {
		t.Fatal(err)
	}
	mkdirCount, uploadCount := len(files.mkdir), len(files.upload)
	if err := executor.Health(context.Background(), user, host, manifest, "task-1", nil); err != nil {
		t.Fatal(err)
	}
	if len(files.mkdir) != mkdirCount || len(files.upload) != uploadCount {
		t.Fatalf("health check changed deployment files: mkdir=%d/%d upload=%d/%d", len(files.mkdir), mkdirCount, len(files.upload), uploadCount)
	}
	if err := executor.Rollback(context.Background(), user, host, manifest, "task-1", nil); err != nil {
		t.Fatal(err)
	}
	if len(files.mkdir) != 1 || len(files.upload) != 1 || len(files.remove) != 2 {
		t.Fatalf("unexpected workspace operations: mkdir=%v upload=%v remove=%v", files.mkdir, files.upload, files.remove)
	}
	wantFile := "/opt/server-panel/compose/deployments/task-1/compose.yaml"
	if files.upload[0] != wantFile || files.remove[1] != wantFile {
		t.Fatalf("compose file path escaped task workspace: %+v", files)
	}
	var actions []string
	for _, request := range docker.requests {
		if request.Action == "status" || request.Action == "compose_validate" || request.Action == "compose_up" || request.Action == "compose_ps" || request.Action == "compose_down" {
			actions = append(actions, request.Action)
		}
	}
	wantActions := []string{"status", "compose_validate", "compose_up", "compose_ps", "compose_down"}
	if len(actions) != len(wantActions) {
		t.Fatalf("compose actions=%v, want %v", actions, wantActions)
	}
	for i := range wantActions {
		if actions[i] != wantActions[i] {
			t.Fatalf("compose actions=%v, want %v", actions, wantActions)
		}
	}
}

func TestAgentExecutorInstallsMissingLegacyComposeWithoutUpgradingDocker(t *testing.T) {
	manifest, _ := Find("compose-demo-agent")
	docker := &composeDockerFake{}
	files := &composeFilesFake{}
	executor := &AgentExecutor{Docker: docker, Files: files, ComposeRoots: []string{"/opt/server-panel/compose"}}
	if err := executor.Install(context.Background(), hosts.User{ID: "admin", Role: "admin"}, hosts.Host{ID: "host-1", ConnectionMode: "agent"}, manifest, "task-2", nil); err != nil {
		t.Fatal(err)
	}
	for _, request := range docker.requests {
		if request.Action == "compose_install" && !request.Confirm {
			t.Fatal("compose installation was not confirmed")
		}
		if request.Action == "docker_upgrade" {
			t.Fatal("Docker upgrade was requested while installing Compose")
		}
	}
}

func TestAgentExecutorComposeFailureCanBeRolledBackSeparately(t *testing.T) {
	manifest, _ := Find("compose-demo-agent")
	docker := &composeDockerFake{composeAvailable: true, failAction: "compose_up"}
	files := &composeFilesFake{}
	executor := &AgentExecutor{Docker: docker, Files: files, ComposeRoots: []string{"/opt/server-panel/compose"}}
	user := hosts.User{ID: "admin", Role: "admin"}
	host := hosts.Host{ID: "host-1", ConnectionMode: "agent"}
	if err := executor.Install(context.Background(), user, host, manifest, "task-3", nil); err == nil {
		t.Fatal("compose failure was reported as success")
	}
	if err := executor.Rollback(context.Background(), user, host, manifest, "task-3", nil); err != nil {
		t.Fatal(err)
	}
	if len(files.remove) != 2 || files.remove[0] != "/opt/server-panel/compose/deployments/task-3" {
		t.Fatalf("compose rollback did not remove its task workspace: %v", files.remove)
	}
}

func TestComposeHealthRejectsMissingRunningService(t *testing.T) {
	manifest, _ := Find("compose-demo-agent")
	docker := &composeDockerFake{composeAvailable: true}
	files := &composeFilesFake{}
	executor := &AgentExecutor{Docker: docker, Files: files, ComposeRoots: []string{"/opt/server-panel/compose"}}
	if err := executor.Install(context.Background(), hosts.User{ID: "admin", Role: "admin"}, hosts.Host{ID: "host-1", ConnectionMode: "agent"}, manifest, "task-health", nil); err != nil {
		t.Fatal(err)
	}
	docker.composeOutput = "Name Command State Ports"
	if err := executor.Health(context.Background(), hosts.User{ID: "admin", Role: "admin"}, hosts.Host{ID: "host-1", ConnectionMode: "agent"}, manifest, "task-health", nil); err == nil {
		t.Fatal("health check accepted a compose_ps response without a running service")
	}
}

func TestComposeHealthRejectsPausedService(t *testing.T) {
	response := protocol.DockerResponse{Containers: []protocol.DockerContainer{{Name: "compose-demo", Status: "Up 30 seconds (Paused)"}}}
	if composeOutputHealthy(response, "compose-demo") {
		t.Fatal("paused compose service was reported as healthy")
	}
}

func TestComposeHealthRetriesStructuredHTTPProbe(t *testing.T) {
	manifest, _ := Find("compose-demo-agent")
	manifest.Health.Probes[0].Interval = 0
	docker := &composeDockerFake{composeAvailable: true, healthFailures: 2}
	files := &composeFilesFake{}
	executor := &AgentExecutor{Docker: docker, Files: files, ComposeRoots: []string{"/opt/server-panel/compose"}}
	if err := executor.Health(context.Background(), hosts.User{ID: "admin", Role: "admin"}, hosts.Host{ID: "host-1", ConnectionMode: "agent"}, manifest, "task-health-retry", nil); err != nil {
		t.Fatal(err)
	}
	if docker.healthCalls != 3 {
		t.Fatalf("health probe calls = %d, want 3", docker.healthCalls)
	}
}

func TestComposeHealthFailsAfterStructuredHTTPProbeRetries(t *testing.T) {
	manifest, _ := Find("compose-demo-agent")
	manifest.Health.Probes[0].Interval = 0
	docker := &composeDockerFake{composeAvailable: true, healthFailures: 4}
	files := &composeFilesFake{}
	executor := &AgentExecutor{Docker: docker, Files: files, ComposeRoots: []string{"/opt/server-panel/compose"}}
	if err := executor.Health(context.Background(), hosts.User{ID: "admin", Role: "admin"}, hosts.Host{ID: "host-1", ConnectionMode: "agent"}, manifest, "task-health-fail", nil); err == nil {
		t.Fatal("health probe failure was reported as success")
	}
	if docker.healthCalls != 4 {
		t.Fatalf("health probe calls = %d, want 4", docker.healthCalls)
	}
}
