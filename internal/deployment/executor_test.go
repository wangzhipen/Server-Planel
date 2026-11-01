package deployment

import (
	"context"
	"strings"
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

type modeRecordingComposeDocker struct {
	*composeDockerFake
	modes []string
}

func (f *modeRecordingComposeDocker) ExecuteWithMode(ctx context.Context, user hosts.User, hostID, mode string, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	f.modes = append(f.modes, mode)
	return f.Execute(ctx, user, hostID, request)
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
	if request.Action == "compose_ps" || request.Action == "project_ps" {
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
	wantActions := []string{"status", "compose_validate", "compose_up", "compose_ps", "compose_ps", "compose_ps", "compose_ps", "compose_down"}
	if len(actions) != len(wantActions) {
		t.Fatalf("compose actions=%v, want %v", actions, wantActions)
	}
	for i := range wantActions {
		if actions[i] != wantActions[i] {
			t.Fatalf("compose actions=%v, want %v", actions, wantActions)
		}
	}
}

func TestDirectComposeExecutorUsesDockerControllersSSHMode(t *testing.T) {
	manifest, ok := Find("compose-demo-agent")
	if !ok {
		t.Fatal("compose manifest is missing")
	}
	docker := &modeRecordingComposeDocker{composeDockerFake: &composeDockerFake{composeAvailable: true}}
	executor := &AgentExecutor{Docker: docker, Files: &composeFilesFake{}, ComposeRoots: []string{"/opt/server-panel/compose"}}
	if err := executor.Install(context.Background(), hosts.User{ID: "admin", Role: "admin"}, hosts.Host{ID: "host-direct", ConnectionMode: "direct"}, manifest, "task-direct-mode", nil); err != nil {
		t.Fatalf("direct Compose installation failed: %v", err)
	}
	if len(docker.modes) == 0 {
		t.Fatal("Compose deployment bypassed the connection-mode-aware Docker controller")
	}
	for _, mode := range docker.modes {
		if mode != "ssh" {
			t.Fatalf("Direct Host must map to Docker Controller mode ssh, got %q in %v", mode, docker.modes)
		}
	}
}

type composeHealthProviderFake struct{ probes []HealthProbe }

func (composeHealthProviderFake) ComposePayload(context.Context, hosts.User, hosts.Host, Manifest, string) ([]byte, error) {
	return nil, nil
}

func (f composeHealthProviderFake) ComposeHealthProbes(context.Context, hosts.User, hosts.Host, Manifest, string) ([]HealthProbe, error) {
	return f.probes, nil
}

type managedProjectProviderFake struct {
	payload ManagedComposeProject
	probes  []HealthProbe
}

func (f managedProjectProviderFake) ComposePayload(context.Context, hosts.User, hosts.Host, Manifest, string) ([]byte, error) {
	return nil, nil
}
func (f managedProjectProviderFake) ManagedComposeProject(context.Context, hosts.User, hosts.Host, Manifest, string) (ManagedComposeProject, bool, error) {
	return f.payload, true, nil
}
func (f managedProjectProviderFake) ComposeHealthProbes(context.Context, hosts.User, hosts.Host, Manifest, string) ([]HealthProbe, error) {
	return f.probes, nil
}

func TestDirectApplicationDeploymentUsesManagedBrokerProject(t *testing.T) {
	manifest, ok := Find("app-nginx")
	if !ok {
		t.Fatal("Nginx deployment manifest is missing")
	}
	project := managedProjectProviderFake{payload: ManagedComposeProject{Name: "app-0123456789abcdef0123456789ab", Content: []byte("services:\n  nginx:\n    image: nginx:1.27.1\n"), ExpectedExisting: false}}
	docker := &composeDockerFake{composeAvailable: true, composeOutput: "Name State\nnginx Up 10 seconds"}
	files := &composeFilesFake{}
	executor := &AgentExecutor{Docker: docker, Files: files, ComposeRoots: []string{"/opt/server-panel/compose"}, ComposeProvider: project}
	user := hosts.User{ID: "admin", Role: "admin"}
	host := hosts.Host{ID: "host-direct", ConnectionMode: "direct"}

	pre, err := executor.CapturePreState(context.Background(), user, host, manifest, "app-task")
	if err != nil {
		t.Fatal(err)
	}
	if !pre.Compose.Known || pre.Compose.Project != project.payload.Name || pre.Compose.File != "" || pre.Compose.Existed {
		t.Fatalf("managed pre-state=%+v", pre.Compose)
	}
	if err = executor.Install(context.Background(), user, host, manifest, "app-task", nil); err != nil {
		t.Fatal(err)
	}
	if err = executor.Health(context.Background(), user, host, manifest, "app-task", nil); err != nil {
		t.Fatal(err)
	}
	if err = executor.Rollback(context.Background(), user, host, manifest, "app-task", nil); err != nil {
		t.Fatal(err)
	}
	if len(files.mkdir) != 0 || len(files.upload) != 0 || len(files.remove) != 0 {
		t.Fatalf("managed project must not use a parallel SFTP Compose workspace: %+v", files)
	}
	var actions []string
	for _, request := range docker.requests {
		if strings.HasPrefix(request.Action, "project_") {
			actions = append(actions, request.Action)
			if request.ProjectName != project.payload.Name {
				t.Fatalf("project request lost the stable instance identity: %+v", request)
			}
			if request.Action == "project_save" && string(request.ComposeContent) != string(project.payload.Content) {
				t.Fatalf("broker received a different Compose payload: %+v", request)
			}
		}
	}
	want := []string{"project_save", "project_validate", "project_up", "project_ps", "project_ps", "project_ps", "project_ps", "project_down"}
	if len(actions) != len(want) {
		t.Fatalf("managed project actions=%v, want %v", actions, want)
	}
	for index := range want {
		if actions[index] != want[index] {
			t.Fatalf("managed project actions=%v, want %v", actions, want)
		}
	}
}

func TestAgentApplicationDeploymentUsesManagedBrokerProject(t *testing.T) {
	manifest, ok := Find("app-nginx")
	if !ok {
		t.Fatal("Nginx deployment manifest is missing")
	}
	project := managedProjectProviderFake{payload: ManagedComposeProject{Name: "app-0123456789abcdef0123456789ab", Content: []byte("services:\n  nginx:\n    image: nginx:1.27.1\n"), ExpectedExisting: false}}
	docker := &composeDockerFake{composeAvailable: true, composeOutput: "Name State\nnginx Up 10 seconds"}
	files := &composeFilesFake{}
	executor := &AgentExecutor{Docker: docker, Files: files, ComposeRoots: []string{"/opt/server-panel/compose"}, ComposeProvider: project}
	user := hosts.User{ID: "admin", Role: "admin"}
	host := hosts.Host{ID: "host-direct", ConnectionMode: "agent"}

	pre, err := executor.CapturePreState(context.Background(), user, host, manifest, "app-task")
	if err != nil {
		t.Fatal(err)
	}
	if !pre.Compose.Known || pre.Compose.Project != project.payload.Name || pre.Compose.File != "" || pre.Compose.Existed {
		t.Fatalf("managed pre-state=%+v", pre.Compose)
	}
	if err = executor.Install(context.Background(), user, host, manifest, "app-task", nil); err != nil {
		t.Fatal(err)
	}
	if err = executor.Health(context.Background(), user, host, manifest, "app-task", nil); err != nil {
		t.Fatal(err)
	}
	if err = executor.Rollback(context.Background(), user, host, manifest, "app-task", nil); err != nil {
		t.Fatal(err)
	}
	if len(files.mkdir) != 0 || len(files.upload) != 0 || len(files.remove) != 0 {
		t.Fatalf("managed project must not use a parallel SFTP Compose workspace: %+v", files)
	}
	var actions []string
	for _, request := range docker.requests {
		if strings.HasPrefix(request.Action, "project_") {
			actions = append(actions, request.Action)
			if request.ProjectName != project.payload.Name {
				t.Fatalf("project request lost the stable instance identity: %+v", request)
			}
			if request.Action == "project_save" && string(request.ComposeContent) != string(project.payload.Content) {
				t.Fatalf("broker received a different Compose payload: %+v", request)
			}
		}
	}
	want := []string{"project_save", "project_validate", "project_up", "project_ps", "project_ps", "project_ps", "project_ps", "project_down"}
	if len(actions) != len(want) {
		t.Fatalf("managed project actions=%v, want %v", actions, want)
	}
	for index := range want {
		if actions[index] != want[index] {
			t.Fatalf("managed project actions=%v, want %v", actions, want)
		}
	}
}

func TestDirectComposeHealthUsesConfiguredProbeAndSSHMode(t *testing.T) {
	manifest, ok := Find("app-nginx")
	if !ok {
		t.Fatal("Nginx deployment manifest is missing")
	}
	docker := &modeRecordingComposeDocker{composeDockerFake: &composeDockerFake{composeAvailable: true}}
	executor := &ComposeExecutor{
		Docker: docker, ComposeRoots: []string{"/opt/server-panel/compose"},
		ComposeProvider: composeHealthProviderFake{probes: []HealthProbe{{Type: "http", URL: "http://127.0.0.1:38127/", Method: "GET", ExpectedStatus: 200, Timeout: 5}}},
	}
	if err := executor.Health(context.Background(), hosts.User{ID: "admin", Role: "admin"}, hosts.Host{ID: "host-direct", ConnectionMode: "direct"}, manifest, "task-health", nil); err != nil {
		t.Fatalf("direct Nginx health verification failed: %v", err)
	}
	found := false
	for _, request := range docker.requests {
		if request.Action == "health_http" {
			found = true
			if request.HealthURL != "http://127.0.0.1:38127/" {
				t.Fatalf("health request used the static manifest port: %+v", request)
			}
		}
	}
	if !found {
		t.Fatal("application health probe was not executed")
	}
	if len(docker.modes) == 0 {
		t.Fatal("direct health probe bypassed the mode-aware Docker Controller")
	}
	for _, mode := range docker.modes {
		if mode != "ssh" {
			t.Fatalf("direct health probe mode = %q, want ssh", mode)
		}
	}
}

func TestDeploymentExecutorRunsStructuredComposeForDirectHost(t *testing.T) {
	manifest, ok := Find("compose-demo-agent")
	if !ok {
		t.Fatal("compose manifest is missing")
	}
	docker := &composeDockerFake{composeAvailable: true}
	files := &composeFilesFake{}
	executor := &AgentExecutor{Docker: docker, Files: files, ComposeRoots: []string{"/opt/server-panel/compose"}}
	user := hosts.User{ID: "admin", Role: "admin"}
	host := hosts.Host{ID: "direct-host", ConnectionMode: "direct"}
	if err := executor.Install(context.Background(), user, host, manifest, "direct-task", nil); err != nil {
		t.Fatalf("direct structured deployment failed: %v", err)
	}
	if len(files.upload) != 1 || files.upload[0] != "/opt/server-panel/compose/deployments/direct-task/compose.yaml" {
		t.Fatalf("direct deployment did not use the task-scoped file path: %+v", files)
	}
	for _, expected := range []string{"status", "compose_validate", "compose_up"} {
		found := false
		for _, request := range docker.requests {
			if request.Action == expected {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("direct deployment did not use structured Docker action %q: %+v", expected, docker.requests)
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
