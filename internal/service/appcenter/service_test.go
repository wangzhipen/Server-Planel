package appcenter

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	coreapp "github.com/dapenginfo/server-panel-v4/internal/appcenter"
	coredeployment "github.com/dapenginfo/server-panel-v4/internal/deployment"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
)

type appHostAccess struct{ host hosts.Host }

func (a appHostAccess) AuthorizeHost(_ hosts.User, id string) (hosts.Host, error) {
	if id != a.host.ID {
		return hosts.Host{}, hosts.ErrDenied
	}
	return a.host, nil
}

func TestNginxAppTemplateUsesPinnedVerifiedOfficialRegistryImage(t *testing.T) {
	template, err := coreapp.NewOfficialTemplateRepository().Get(context.Background(), "nginx")
	if err != nil {
		t.Fatal(err)
	}
	const expected = "public.ecr.aws/nginx/nginx:1.27.1"
	if got := appTemplateImage(template); got != expected {
		t.Fatalf("App Center preflight image=%q, want %q", got, expected)
	}
	manifest, err := coredeployment.ComposeFile(template.CurrentVersion().DeploymentID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(manifest), "image: "+expected) {
		t.Fatalf("Nginx App Center manifest does not use the same pinned official image %q:\n%s", expected, manifest)
	}
}

type appDeploymentStub struct {
	env  coredeployment.Environment
	task coredeployment.Task
}

func (s appDeploymentStub) Plan(context.Context, hosts.User, string, string) (coredeployment.Manifest, coredeployment.Environment, coredeployment.PrerequisiteResult, []string, []string, error) {
	return coredeployment.Manifest{ID: "app-nginx"}, s.env, coredeployment.PrerequisiteResult{Available: true}, nil, nil, nil
}
func (s *appDeploymentStub) Create(_ context.Context, _ hosts.User, id, host string, _ bool) (coredeployment.Task, error) {
	s.task = coredeployment.Task{ID: "task-1", DeploymentID: id, HostID: host, Status: coredeployment.Pending}
	return s.task, nil
}
func (s *appDeploymentStub) Start(_ context.Context, _ hosts.User, id string) (coredeployment.Task, error) {
	s.task.ID = id
	s.task.Status = coredeployment.Checking
	return s.task, nil
}
func (s *appDeploymentStub) Get(context.Context, hosts.User, string) (coredeployment.Task, error) {
	return s.task, nil
}
func (s *appDeploymentStub) Logs(context.Context, hosts.User, string) ([]coredeployment.Log, error) {
	return nil, nil
}
func (s *appDeploymentStub) Rollback(context.Context, hosts.User, string, bool) (coredeployment.Task, error) {
	return s.task, nil
}

type appDockerStub struct {
	snapshot  DockerSnapshot
	requests  *[]protocol.DockerRequest
	responses map[string][]protocol.DockerResponse
	errors    map[string][]error
}

type dockerTaskRuntimeStub struct {
	appDockerStub
	tasks    map[string]DockerMutationTask
	requests []protocol.DockerRequest
	nextTask string
}

func (s *dockerTaskRuntimeStub) SubmitDockerMutation(_ context.Context, actor hosts.User, hostID string, request protocol.DockerRequest, accepted func(DockerMutationTask) error) (DockerMutationTask, error) {
	request.ProjectOwner = actor.ID
	s.requests = append(s.requests, request)
	if s.nextTask == "" {
		s.nextTask = "docker-task-1"
	}
	task := DockerMutationTask{ID: s.nextTask, UserID: actor.ID, HostID: hostID, Source: "docker", Status: "queued"}
	if accepted != nil {
		if err := accepted(task); err != nil {
			return task, err
		}
	}
	if s.tasks == nil {
		s.tasks = map[string]DockerMutationTask{}
	}
	s.tasks[task.ID] = task
	return task, nil
}

func (s *dockerTaskRuntimeStub) GetDockerTask(_ context.Context, _ hosts.User, id string) (DockerMutationTask, error) {
	task, ok := s.tasks[id]
	if !ok {
		return DockerMutationTask{}, coreapp.ErrInstanceNotFound
	}
	return task, nil
}

func (s appDockerStub) Snapshot(context.Context, hosts.User, string) (DockerSnapshot, error) {
	return s.snapshot, nil
}
func (s appDockerStub) Logs(context.Context, hosts.User, string, string, int) ([]string, error) {
	return []string{"safe log"}, nil
}
func (s appDockerStub) Action(_ context.Context, _ hosts.User, _ string, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	if s.requests != nil {
		*s.requests = append(*s.requests, request)
	}
	if queue := s.errors[request.Action]; len(queue) > 0 {
		err := queue[0]
		s.errors[request.Action] = queue[1:]
		return protocol.DockerResponse{}, err
	}
	if queue := s.responses[request.Action]; len(queue) > 0 {
		response := queue[0]
		s.responses[request.Action] = queue[1:]
		return response, nil
	}
	if request.Action == "project_policy_get" {
		policy, _ := json.Marshal(managedProjectPolicyProbe{Images: []string{"public.ecr.aws/nginx/nginx:1.27.1", "redis:7.4", "postgres:16"}, PortMin: 1024, PortMax: 60000, CPUMilli: 500, MemoryMiB: 1024})
		return protocol.DockerResponse{Success: true, Output: string(policy)}, nil
	}
	if request.Action == "project_exists" {
		return protocol.DockerResponse{Success: true, Output: `{"exists":false}`}, nil
	}
	return protocol.DockerResponse{Success: true}, nil
}

type appManagedWorkspaceStub struct {
	roots []coredeployment.HostManagedRoots
	dirs  []string
}

func (s *appManagedWorkspaceStub) RemoveData(context.Context, hosts.User, string, string) error {
	return nil
}
func (s *appManagedWorkspaceStub) ManagedRoots(context.Context, hosts.User, string) (coredeployment.HostManagedRoots, error) {
	if len(s.roots) == 0 {
		return coredeployment.HostManagedRoots{}, nil
	}
	return s.roots[0], nil
}
func (s *appManagedWorkspaceStub) EnsureDirectory(_ context.Context, _ hosts.User, _ string, name string) error {
	s.dirs = append(s.dirs, name)
	return nil
}

func TestPreflightBlocksMissingCompose(t *testing.T) {
	deployment := &appDeploymentStub{env: coredeployment.Environment{DockerInstalled: true, DockerRunning: true, ComposeAvailable: false}}
	service := NewService(coreapp.NewOfficialTemplateRepository(), coreapp.NewMemoryInstanceRepository(), coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "host-1", Enabled: true}}, deployment, appDockerStub{}, nil)
	result, err := service.Preflight(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "nginx", "host-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.CanInstall || result.Status != "BLOCKED" {
		t.Fatalf("preflight=%+v", result)
	}
}

func TestPreflightAllowsLiveDirectSSHHostWithDockerCompose(t *testing.T) {
	deployment := &appDeploymentStub{env: coredeployment.Environment{
		DirectConnection: true, OnlineKnown: true, Online: true,
		DockerInstalled: true, DockerRunning: true, ComposeAvailable: true,
		ComposeCommand: "docker compose", Architecture: "amd64",
		DiskBytes: 8 << 30, MemoryBytes: 2 << 30,
		Capabilities: []string{"docker_management", "docker_compose"},
	}}
	service := NewService(coreapp.NewOfficialTemplateRepository(), coreapp.NewMemoryInstanceRepository(), coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "direct-host", Enabled: true, ConnectionMode: "direct"}}, deployment, appDockerStub{}, nil)
	result, err := service.Preflight(context.Background(), hosts.User{ID: "operator", Role: "operator"}, "nginx", "direct-host", map[string]int{"http": 38080})
	if err != nil {
		t.Fatal(err)
	}
	if !result.CanInstall || result.Status != "PASS" {
		t.Fatalf("live Direct SSH host with Docker Compose should pass preflight: %+v", result)
	}
}

func TestPreflightBlocksUnknownCapacity(t *testing.T) {
	for _, resources := range [][2]int64{{0, 2 << 30}, {8 << 30, 0}, {0, 0}} {
		deployment := &appDeploymentStub{env: coredeployment.Environment{
			DirectConnection: true, OnlineKnown: true, Online: true,
			DockerInstalled: true, DockerRunning: true, ComposeAvailable: true,
			Architecture: "amd64", DiskBytes: resources[0], MemoryBytes: resources[1],
			Capabilities: []string{"docker_management", "docker_compose"},
		}}
		s := NewService(coreapp.NewOfficialTemplateRepository(), coreapp.NewMemoryInstanceRepository(), coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "host-1", Enabled: true, ConnectionMode: "direct"}}, deployment, appDockerStub{}, nil)
		result, err := s.Preflight(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "nginx", "host-1", nil)
		if err != nil || result.CanInstall || result.Status != "BLOCKED" || !containsString(result.Errors, "主机资源信息未返回，无法完成磁盘/内存的精确校验") {
			t.Fatalf("unknown capacity accepted: %+v %v", result, err)
		}
	}
}

func TestPreflightReportsIndependentImageResourceAndPortBlockersTogether(t *testing.T) {
	deployment := &appDeploymentStub{env: coredeployment.Environment{DirectConnection: true, OnlineKnown: true, Online: true, DockerInstalled: true, DockerRunning: true, ComposeAvailable: true, Architecture: "amd64", DiskBytes: 8 << 30, MemoryBytes: 2 << 30}}
	docker := appDockerStub{responses: map[string][]protocol.DockerResponse{"project_policy_get": {{Success: true, Output: `{"images":["busybox:1.36"],"portMin":10240,"portMax":60000,"cpuMilli":50,"memoryMiB":32}`}}}}
	s := NewService(coreapp.NewOfficialTemplateRepository(), coreapp.NewMemoryInstanceRepository(), coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "host-1", Enabled: true, ConnectionMode: "direct"}}, deployment, docker, nil)
	r, err := s.Preflight(context.Background(), hosts.User{ID: "operator", Role: "operator"}, "nginx", "host-1", map[string]int{"http": 8080})
	if err != nil || r.CanInstall {
		t.Fatalf("unexpected preflight: %+v %v", r, err)
	}
	for _, want := range []string{"Docker 管理策略未批准此官方应用镜像", "Docker 管理策略资源上限低于此应用所需限制", "应用端口不在受限 Docker 策略范围内"} {
		if !containsString(r.Errors, want) {
			t.Fatalf("independent blocker %q missing: %+v", want, r)
		}
	}
}

func TestPreflightBlocksManagedProjectPolicyBelowApplicationResourceBounds(t *testing.T) {
	deployment := &appDeploymentStub{env: coredeployment.Environment{
		DirectConnection: true, OnlineKnown: true, Online: true,
		DockerInstalled: true, DockerRunning: true, ComposeAvailable: true,
		ComposeCommand: "docker compose", Architecture: "amd64",
		DiskBytes: 8 << 30, MemoryBytes: 2 << 30,
		Capabilities: []string{"docker_management", "docker_compose"},
	}}
	docker := appDockerStub{responses: map[string][]protocol.DockerResponse{
		"project_policy_get": {{Success: true, Output: `{"images":["public.ecr.aws/nginx/nginx:1.27.1"],"portMin":10240,"portMax":60000,"cpuMilli":100,"memoryMiB":64}`}},
	}}
	service := NewService(coreapp.NewOfficialTemplateRepository(), coreapp.NewMemoryInstanceRepository(), coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "direct-host", Enabled: true, ConnectionMode: "direct"}}, deployment, docker, nil)
	result, err := service.Preflight(context.Background(), hosts.User{ID: "operator", Role: "operator"}, "nginx", "direct-host", map[string]int{"http": 38080})
	if err != nil {
		t.Fatal(err)
	}
	if result.CanInstall || result.Status != "BLOCKED" || !containsString(result.Errors, "Docker 管理策略资源上限低于此应用所需限制") {
		t.Fatalf("preflight did not explain the insufficient broker resource policy: %+v", result)
	}
}

func TestPreflightExplainsDirectSSHConnectivityFailure(t *testing.T) {
	deployment := &appDeploymentStub{env: coredeployment.Environment{DirectConnection: true, OnlineKnown: true, Online: false}}
	service := NewService(coreapp.NewOfficialTemplateRepository(), coreapp.NewMemoryInstanceRepository(), coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "direct-host", Enabled: true, ConnectionMode: "direct"}}, deployment, appDockerStub{}, nil)
	result, err := service.Preflight(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "nginx", "direct-host", nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.CanInstall || result.Status != "BLOCKED" || len(result.Errors) == 0 || result.Errors[0] != "Direct SSH 主机当前无法连接" {
		t.Fatalf("Direct SSH failure must remain blocked with an actionable reason: %+v", result)
	}
}

func TestInstallStoresOnlySecretMetadata(t *testing.T) {
	deployment := &appDeploymentStub{env: coredeployment.Environment{DockerInstalled: true, DockerRunning: true, ComposeAvailable: true, ComposeCommand: "docker compose", DiskBytes: 8 << 30, MemoryBytes: 2 << 30}}
	repository := coreapp.NewMemoryInstanceRepository()
	service := NewService(coreapp.NewOfficialTemplateRepository(), repository, coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "host-1", Enabled: true}}, deployment, appDockerStub{}, nil)
	instance, _, err := service.Install(context.Background(), hosts.User{ID: "admin", Role: "admin"}, InstallInput{TemplateID: "postgresql", HostID: "host-1", Values: map[string]any{"database": "panel", "user": "panel", "password": "secret-value"}, Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := instance.Configuration.Values["password"]; ok {
		t.Fatal("secret was returned in public configuration")
	}
	if len(instance.Configuration.SecretKeys) != 1 {
		t.Fatalf("configuration=%+v", instance.Configuration)
	}
}

func TestInstallClaimsDurableLeaseAfterCreatingInstance(t *testing.T) {
	database, err := migration.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	deployment := &appDeploymentStub{env: coredeployment.Environment{DockerInstalled: true, DockerRunning: true, ComposeAvailable: true, ComposeCommand: "docker compose", DiskBytes: 8 << 30, MemoryBytes: 2 << 30}}
	service := NewService(coreapp.NewOfficialTemplateRepository(), coreapp.NewSQLiteInstanceRepository(database.Database()), coreapp.NewSQLiteSecretVault(database.Database(), nil), appHostAccess{host: hosts.Host{ID: "host-1", Enabled: true}}, deployment, appDockerStub{}, nil)
	if _, _, err := service.Install(context.Background(), hosts.User{ID: "admin", Role: "admin"}, InstallInput{TemplateID: "nginx", HostID: "host-1", Confirm: true}); err != nil {
		t.Fatalf("durable SQLite install failed before deployment: %v", err)
	}
	var templateCount, versionCount int
	if err := database.Database().QueryRow(`SELECT count(*) FROM app_templates WHERE id='nginx'`).Scan(&templateCount); err != nil {
		t.Fatal(err)
	}
	if err := database.Database().QueryRow(`SELECT count(*) FROM app_template_versions WHERE template_id='nginx' AND version='1.27.1'`).Scan(&versionCount); err != nil {
		t.Fatal(err)
	}
	if templateCount != 1 || versionCount != 1 {
		t.Fatalf("server-owned catalog registration template=%d version=%d, want one each", templateCount, versionCount)
	}
}

func TestDirectInstallUsesRootOwnedBrokerProjectData(t *testing.T) {
	deployment := &appDeploymentStub{env: coredeployment.Environment{DockerInstalled: true, DockerRunning: true, ComposeAvailable: true, ComposeCommand: "docker compose", DiskBytes: 8 << 30, MemoryBytes: 2 << 30, DirectConnection: true, OnlineKnown: true, Online: true}}
	workspace := &appManagedWorkspaceStub{roots: []coredeployment.HostManagedRoots{{Compose: "/home/ubuntu/.local/share/server-panel/compose", Applications: "/home/ubuntu/.local/share/server-panel/apps"}}}
	repository := coreapp.NewMemoryInstanceRepository()
	service := NewService(coreapp.NewOfficialTemplateRepository(), repository, coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "direct-host", Enabled: true, ConnectionMode: "direct"}}, deployment, appDockerStub{}, nil)
	service.Data = workspace
	instance, _, err := service.Install(context.Background(), hosts.User{ID: "admin", Role: "admin"}, InstallInput{TemplateID: "nginx", HostID: "direct-host", InstanceID: "acceptance-one", Confirm: true})
	if err != nil {
		t.Fatalf("Direct SSH install was rejected: %v", err)
	}
	if len(instance.Volumes) != 1 || instance.Volumes[0].StorageMode != coreapp.VolumeStorageBrokerProject || instance.Volumes[0].HostPath != "" {
		t.Fatalf("Direct application volume must be private to the managed broker project: %+v", instance.Volumes)
	}
	if !regexp.MustCompile(`^app-[a-f0-9]{28}$`).MatchString(instance.ComposeProject) {
		t.Fatalf("Direct app project name is not a stable broker-safe identifier: %q", instance.ComposeProject)
	}
	if len(workspace.dirs) != 0 {
		t.Fatalf("broker-managed app data must not create a parallel SFTP data directory: %v", workspace.dirs)
	}
	manifest, ok := coredeployment.Find("app-nginx")
	if !ok {
		t.Fatal("Nginx deployment manifest is missing")
	}
	payload, enabled, err := service.ManagedComposeProject(context.Background(), hosts.User{ID: "admin", Role: "admin"}, hosts.Host{ID: "direct-host", ConnectionMode: "direct"}, manifest, instance.DeploymentTaskID)
	if err != nil || !enabled {
		t.Fatalf("managed broker payload enabled=%v err=%v", enabled, err)
	}
	if payload.Name != instance.ComposeProject || !strings.Contains(string(payload.Content), "./files:/usr/share/nginx/html:ro") || strings.Contains(string(payload.Content), "/home/") {
		t.Fatalf("application payload did not use its stable private broker project: %+v\n%s", payload, payload.Content)
	}
	if payload.ExpectedExisting || payload.Files["index.html"] == "" || !strings.Contains(payload.Files["index.html"], "Server Panel") {
		t.Fatalf("fresh Nginx project must seed its private document root with a safe welcome page: %+v", payload)
	}
	if _, _, err := bindingsWithManagedRoot(coreapp.AppTemplate{ID: "nginx", Ports: []coreapp.PortSpec{{Name: "http", Protocol: "tcp", ContainerPort: 80, DefaultPort: 38080, Mutable: true}}, Volumes: []coreapp.VolumeSpec{{Name: "html", ContainerPath: "/usr/share/nginx/html", DefaultPath: "/opt/server-panel/apps/nginx/html", AllowedRoots: []string{"/opt/server-panel/apps"}, Persistent: true, Mutable: true}}}, nil, map[string]string{"html": "/home/ubuntu/.local/share/server-panel/apps/nginx/other/html"}, "/home/ubuntu/.local/share/server-panel/apps/nginx/acceptance-one"); err == nil {
		t.Fatal("Direct volume binding crossed into another instance's data directory")
	}
}

func TestDirectManagedComposeProjectPreservesBrokerOwnedFilesForExistingApp(t *testing.T) {
	ctx := context.Background()
	repository := coreapp.NewMemoryInstanceRepository()
	project := brokerProjectName("existing-nginx-app")
	instance, err := repository.Create(ctx, coreapp.AppInstance{
		ID: "existing-nginx-app", TemplateID: "nginx", TemplateVersion: "1.27.1", HostID: "direct-host",
		Status: coreapp.InstanceRunning, RuntimeType: "docker-compose", DeploymentTaskID: "existing-nginx-task", ComposeProject: project,
		Volumes: []coreapp.VolumeBinding{{Name: "html", ContainerPath: "/usr/share/nginx/html", Persistent: true, StorageMode: coreapp.VolumeStorageBrokerProject}},
	})
	if err != nil {
		t.Fatal(err)
	}
	userFiles := map[string]string{"index.html": "user managed content"}
	readOutput, err := json.Marshal(map[string]any{"composeContent": "services:\n  nginx:\n    image: public.ecr.aws/nginx/nginx:1.27.1\n", "projectFiles": userFiles})
	if err != nil {
		t.Fatal(err)
	}
	requests := []protocol.DockerRequest{}
	docker := appDockerStub{requests: &requests, responses: map[string][]protocol.DockerResponse{
		"project_read": {{Success: true, Output: string(readOutput)}},
	}}
	service := NewService(coreapp.NewOfficialTemplateRepository(), repository, coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "direct-host", Enabled: true, ConnectionMode: "direct"}}, &appDeploymentStub{}, docker, nil)
	manifest, ok := coredeployment.Find("app-nginx")
	if !ok {
		t.Fatal("Nginx deployment manifest is missing")
	}
	payload, enabled, err := service.ManagedComposeProject(ctx, hosts.User{ID: "admin", Role: "admin"}, hosts.Host{ID: "direct-host", ConnectionMode: "direct"}, manifest, instance.DeploymentTaskID)
	if err != nil || !enabled {
		t.Fatalf("existing managed broker project enabled=%v err=%v", enabled, err)
	}
	if !payload.ExpectedExisting || payload.Files["index.html"] != userFiles["index.html"] {
		t.Fatalf("existing broker-owned project files were not preserved: %+v", payload)
	}
	if len(requests) != 1 || requests[0].Action != "project_read" || requests[0].ProjectName != project {
		t.Fatalf("existing project files were not read through the authorized broker action: %+v", requests)
	}
	if _, enabled, readErr := service.ManagedComposeProject(ctx, hosts.User{ID: "admin", Role: "admin"}, hosts.Host{ID: "direct-host", ConnectionMode: "direct"}, manifest, instance.DeploymentTaskID); enabled || readErr == nil {
		t.Fatalf("an unreadable existing project must fail closed instead of replacing its files: enabled=%v err=%v", enabled, readErr)
	}
}

func TestDirectBrokerUninstallDeleteDataIsOneRetryableTask(t *testing.T) {
	repository := coreapp.NewMemoryInstanceRepository()
	instance, err := repository.Create(context.Background(), coreapp.AppInstance{
		ID: "direct-app-delete", TemplateID: "nginx", TemplateVersion: "1.27.1", HostID: "direct-host",
		Status: coreapp.InstanceRunning, RuntimeType: "docker-compose", ComposeProject: brokerProjectName("direct-app-delete"),
		Volumes:          []coreapp.VolumeBinding{{Name: "html", ContainerPath: "/usr/share/nginx/html", Persistent: true, StorageMode: coreapp.VolumeStorageBrokerProject}},
		DeploymentTaskID: "install-task",
	})
	if err != nil {
		t.Fatal(err)
	}
	docker := &dockerTaskRuntimeStub{nextTask: "delete-data-first-attempt"}
	service := NewService(coreapp.NewOfficialTemplateRepository(), repository, coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "direct-host", Enabled: true, ConnectionMode: "direct"}}, &appDeploymentStub{task: coredeployment.Task{ID: "install-task", Status: coredeployment.Completed}}, docker, nil)
	actor := hosts.User{ID: "admin", Role: "admin"}
	_, first, err := service.Uninstall(context.Background(), actor, instance.ID, true, true, true)
	if err != nil {
		t.Fatalf("first uninstall submit failed: %v", err)
	}
	if first.TaskID != "delete-data-first-attempt" || !docker.requests[0].DeleteData {
		t.Fatalf("delete-data intent was not attached to durable task: deployment=%+v request=%+v", first, docker.requests)
	}
	failed := docker.tasks[first.TaskID]
	failed.Status, failed.Error = "failed", "Managed project data could not be removed"
	docker.tasks[failed.ID] = failed
	item, getErr := service.GetInstance(context.Background(), actor, instance.ID)
	if getErr != nil || item.Status != coreapp.InstanceDegraded {
		t.Fatalf("failed deletion task was not surfaced for retry: item=%+v err=%v", item, getErr)
	}
	docker.nextTask = "delete-data-retry"
	_, retry, err := service.Uninstall(context.Background(), actor, instance.ID, true, true, true)
	if err != nil || retry.TaskID != docker.nextTask {
		t.Fatalf("failed data deletion could not be retried as a new task: deployment=%+v err=%v", retry, err)
	}
	if len(docker.requests) != 2 || docker.requests[0].Action != "project_uninstall" || docker.requests[1].Action != "project_uninstall" || !docker.requests[1].DeleteData {
		t.Fatalf("retry did not preserve the structured idempotent uninstall request: %+v", docker.requests)
	}
}

func TestDirectBrokerActionsUseTaskCenterAndProjectStateFollowsTask(t *testing.T) {
	repository := coreapp.NewMemoryInstanceRepository()
	instance, err := repository.Create(context.Background(), coreapp.AppInstance{
		ID: "direct-action-task", TemplateID: "nginx", TemplateVersion: "1.27.1", HostID: "direct-host",
		Status: coreapp.InstanceStopped, RuntimeType: "docker-compose", ComposeProject: brokerProjectName("direct-action-task"),
		Ports:   []coreapp.PortBinding{{Name: "http", Protocol: "tcp", ContainerPort: 80, HostPort: 18361}},
		Volumes: []coreapp.VolumeBinding{{Name: "html", ContainerPath: "/usr/share/nginx/html", Persistent: true, StorageMode: coreapp.VolumeStorageBrokerProject}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var healthRequests []protocol.DockerRequest
	docker := &dockerTaskRuntimeStub{nextTask: "project-start-task"}
	docker.appDockerStub.requests = &healthRequests
	service := NewService(coreapp.NewOfficialTemplateRepository(), repository, coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "direct-host", Enabled: true, ConnectionMode: "direct"}}, &appDeploymentStub{}, docker, nil)
	actor := hosts.User{ID: "admin", Role: "admin"}

	accepted, deployment, err := service.Action(context.Background(), actor, instance.ID, ActionInput{Action: "start", Confirm: true})
	if err != nil {
		t.Fatalf("Action() error=%v", err)
	}
	if accepted.Status != coreapp.InstanceStopped || deployment.TaskID != "project-start-task" || deployment.Status != "queued" {
		t.Fatalf("accepted action was projected as complete: instance=%+v deployment=%+v", accepted, deployment)
	}
	if len(docker.requests) != 1 || docker.requests[0].Action != "project_up" || docker.requests[0].ProjectOwner != actor.ID {
		t.Fatalf("expected one owner-scoped task submission, got %+v", docker.requests)
	}
	if _, _, err = service.Action(context.Background(), actor, instance.ID, ActionInput{Action: "restart", Confirm: true}); !errors.Is(err, coreapp.ErrConflict) {
		t.Fatalf("second action while task is queued should conflict, got %v", err)
	}
	if len(docker.requests) != 1 {
		t.Fatalf("conflicting operation submitted a second mutation: %+v", docker.requests)
	}

	completed := docker.tasks[deployment.TaskID]
	completed.Status = "success"
	docker.tasks[deployment.TaskID] = completed
	projected, err := service.GetInstance(context.Background(), actor, instance.ID)
	if err != nil || projected.Status != coreapp.InstanceRunning || projected.Health.Status != "healthy" || projected.Health.CheckedAt == "" {
		t.Fatalf("successful Task Center completion was not health-verified: instance=%+v err=%v", projected, err)
	}
	if len(healthRequests) != 1 || healthRequests[0].Action != "health_http" || healthRequests[0].HealthURL != "http://127.0.0.1:18361/" {
		t.Fatalf("application start did not perform its configured real health probe: %+v", healthRequests)
	}
	if again, getErr := service.GetInstance(context.Background(), actor, instance.ID); getErr != nil || again.Health.Status != "healthy" || len(healthRequests) != 1 {
		t.Fatalf("verified healthy state was not stable across refresh: instance=%+v probes=%d err=%v", again, len(healthRequests), getErr)
	}
	history, err := repository.ListDeployments(context.Background(), instance.ID)
	if err != nil || len(history) != 1 || history[0].Status != "success" {
		t.Fatalf("deployment projection did not follow authoritative task: history=%+v err=%v", history, err)
	}
}

func TestManagedApplicationStartHealthFailureProjectsDegradedOnce(t *testing.T) {
	ctx := context.Background()
	repository := coreapp.NewMemoryInstanceRepository()
	instance, err := repository.Create(ctx, coreapp.AppInstance{
		ID: "direct-action-health-failed", TemplateID: "nginx", TemplateVersion: "1.27.1", HostID: "direct-host",
		Status: coreapp.InstanceStopped, RuntimeType: "docker-compose", ComposeProject: brokerProjectName("direct-action-health-failed"),
		Ports:   []coreapp.PortBinding{{Name: "http", Protocol: "tcp", ContainerPort: 80, HostPort: 18362}},
		Volumes: []coreapp.VolumeBinding{{Name: "html", ContainerPath: "/usr/share/nginx/html", Persistent: true, StorageMode: coreapp.VolumeStorageBrokerProject}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = repository.AddDeployment(ctx, coreapp.AppDeployment{InstanceID: instance.ID, TaskID: "project-start-health-task", Operation: "start", Status: "queued"}); err != nil {
		t.Fatal(err)
	}
	var healthRequests []protocol.DockerRequest
	docker := &dockerTaskRuntimeStub{appDockerStub: appDockerStub{
		requests:  &healthRequests,
		responses: map[string][]protocol.DockerResponse{"health_http": {{Success: false, StatusCode: 503, Error: "upstream returned 503"}}},
	}, tasks: map[string]DockerMutationTask{"project-start-health-task": {ID: "project-start-health-task", UserID: "admin", HostID: "direct-host", Source: "docker", Status: "success"}}}
	service := NewService(coreapp.NewOfficialTemplateRepository(), repository, coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "direct-host", Enabled: true, ConnectionMode: "direct"}}, &appDeploymentStub{}, docker, nil)
	actor := hosts.User{ID: "admin", Role: "admin"}
	projected, err := service.GetInstance(ctx, actor, instance.ID)
	if err != nil || projected.Status != coreapp.InstanceDegraded || projected.Health.Status != "unhealthy" {
		t.Fatalf("failed post-start health probe was reported ready: instance=%+v err=%v", projected, err)
	}
	if len(healthRequests) != 1 || healthRequests[0].Action != "health_http" {
		t.Fatalf("expected one bounded HTTP health probe, got %+v", healthRequests)
	}
	if again, getErr := service.GetInstance(ctx, actor, instance.ID); getErr != nil || again.Status != coreapp.InstanceDegraded || len(healthRequests) != 1 {
		t.Fatalf("failed health result was retried on each read: instance=%+v probes=%d err=%v", again, len(healthRequests), getErr)
	}
}

func TestDirectBrokerActionFailureCannotProjectRunning(t *testing.T) {
	repository := coreapp.NewMemoryInstanceRepository()
	instance, err := repository.Create(context.Background(), coreapp.AppInstance{
		ID: "direct-action-failed", TemplateID: "nginx", TemplateVersion: "1.27.1", HostID: "direct-host",
		Status: coreapp.InstanceStopped, RuntimeType: "docker-compose", ComposeProject: brokerProjectName("direct-action-failed"),
		Volumes: []coreapp.VolumeBinding{{Name: "html", ContainerPath: "/usr/share/nginx/html", Persistent: true, StorageMode: coreapp.VolumeStorageBrokerProject}},
	})
	if err != nil {
		t.Fatal(err)
	}
	docker := &dockerTaskRuntimeStub{nextTask: "project-start-failed"}
	service := NewService(coreapp.NewOfficialTemplateRepository(), repository, coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "direct-host", Enabled: true, ConnectionMode: "direct"}}, &appDeploymentStub{}, docker, nil)
	actor := hosts.User{ID: "admin", Role: "admin"}
	if _, deployment, submitErr := service.Action(context.Background(), actor, instance.ID, ActionInput{Action: "start", Confirm: true}); submitErr != nil || deployment.TaskID == "" {
		t.Fatalf("accepted mutation task=%+v err=%v", deployment, submitErr)
	}
	failed := docker.tasks["project-start-failed"]
	failed.Status, failed.Error = "failed", "Docker verification failed"
	docker.tasks[failed.ID] = failed
	projected, err := service.GetInstance(context.Background(), actor, instance.ID)
	if err != nil || projected.Status != coreapp.InstanceDegraded || projected.Health.Status != "unhealthy" {
		t.Fatalf("failed task was reported as running: instance=%+v err=%v", projected, err)
	}
}

func TestManagedApplicationUninstallUsesTaskCenterAndWaitsForVerifiedTask(t *testing.T) {
	repository := coreapp.NewMemoryInstanceRepository()
	instance, err := repository.Create(context.Background(), coreapp.AppInstance{
		ID: "managed-app-uninstall", TemplateID: "nginx", TemplateVersion: "1.27.1", HostID: "direct-host",
		Status: coreapp.InstanceRunning, RuntimeType: "docker-compose", ComposeProject: brokerProjectName("managed-app-uninstall"),
		Volumes: []coreapp.VolumeBinding{{Name: "html", ContainerPath: "/usr/share/nginx/html", Persistent: true, StorageMode: coreapp.VolumeStorageBrokerProject}},
	})
	if err != nil {
		t.Fatal(err)
	}
	docker := &dockerTaskRuntimeStub{nextTask: "app-uninstall-task"}
	service := NewService(coreapp.NewOfficialTemplateRepository(), repository, coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "direct-host", Enabled: true, ConnectionMode: "direct"}}, &appDeploymentStub{}, docker, nil)
	actor := hosts.User{ID: "admin", Role: "admin"}

	accepted, deployment, err := service.Uninstall(context.Background(), actor, instance.ID, true, true, true)
	if err != nil {
		t.Fatalf("Uninstall() error=%v", err)
	}
	if accepted.Status != coreapp.InstanceUninstalling || deployment.Operation != "uninstall_delete_data" || deployment.TaskID != "app-uninstall-task" || deployment.Status != "queued" {
		t.Fatalf("uninstall was not represented by one pending task: item=%+v deployment=%+v", accepted, deployment)
	}
	if len(docker.requests) != 1 || docker.requests[0].Action != "project_uninstall" || !docker.requests[0].DeleteData || docker.requests[0].ProjectOwner != actor.ID {
		t.Fatalf("uninstall did not submit the owner-scoped structured task: %+v", docker.requests)
	}
	if _, _, err = service.Uninstall(context.Background(), actor, instance.ID, true, true, true); !errors.Is(err, coreapp.ErrConflict) {
		t.Fatalf("duplicate uninstall should be blocked while task is active, got %v", err)
	}
	t.Run("deleting kept data that fails leaves the app uninstalled", func(t *testing.T) {
		kept, createErr := repository.Create(context.Background(), coreapp.AppInstance{
			ID: "kept-data", TemplateID: "redis", TemplateVersion: "7.4", Name: "Kept", HostID: "direct-host", Status: coreapp.InstanceRemoved, RuntimeType: "docker-compose",
			ComposeProject: instance.ComposeProject,
			Volumes:        []coreapp.VolumeBinding{{Name: "data", ContainerPath: "/data", Persistent: true, StorageMode: coreapp.VolumeStorageBrokerProject}},
		})
		if createErr != nil {
			t.Fatal(createErr)
		}
		docker.nextTask = "kept-delete-task"
		accepted, deletion, uninstallErr := service.Uninstall(context.Background(), actor, kept.ID, true, true, true)
		if uninstallErr != nil || accepted.Status != coreapp.InstanceRemoved {
			t.Fatalf("delete of kept data: item=%+v err=%v", accepted, uninstallErr)
		}
		failed := docker.tasks[deletion.TaskID]
		failed.Status = "failed"
		docker.tasks[failed.ID] = failed
		after, getErr := service.GetInstance(context.Background(), actor, kept.ID)
		if getErr != nil || after.Status != coreapp.InstanceRemoved {
			t.Fatalf("a failed deletion revived the app: item=%+v err=%v", after, getErr)
		}
		docker.nextTask = "app-uninstall-task"
	})

	task := docker.tasks[deployment.TaskID]
	task.Status = "success"
	docker.tasks[task.ID] = task
	removed, err := service.GetInstance(context.Background(), actor, instance.ID)
	if err != nil || removed.Status != coreapp.InstanceRemoved || removed.Health.Reason != "应用与受管数据已删除并核验" {
		t.Fatalf("verified Task Center success was not reconciled to removed: item=%+v err=%v", removed, err)
	}
	history, err := repository.ListDeployments(context.Background(), instance.ID)
	if err != nil || len(history) != 1 || history[0].Status != "success" {
		t.Fatalf("uninstall history did not follow Task Center: history=%+v err=%v", history, err)
	}
}

func TestManagedApplicationUninstallFailureRemainsRetryable(t *testing.T) {
	repository := coreapp.NewMemoryInstanceRepository()
	instance, err := repository.Create(context.Background(), coreapp.AppInstance{
		ID: "managed-app-uninstall-failed", TemplateID: "nginx", TemplateVersion: "1.27.1", HostID: "direct-host",
		Status: coreapp.InstanceRunning, RuntimeType: "docker-compose", ComposeProject: brokerProjectName("managed-app-uninstall-failed"),
		Volumes: []coreapp.VolumeBinding{{Name: "html", ContainerPath: "/usr/share/nginx/html", Persistent: true, StorageMode: coreapp.VolumeStorageBrokerProject}},
	})
	if err != nil {
		t.Fatal(err)
	}
	docker := &dockerTaskRuntimeStub{nextTask: "app-uninstall-failed-task"}
	service := NewService(coreapp.NewOfficialTemplateRepository(), repository, coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "direct-host", Enabled: true, ConnectionMode: "direct"}}, &appDeploymentStub{}, docker, nil)
	actor := hosts.User{ID: "admin", Role: "admin"}
	_, deployment, err := service.Uninstall(context.Background(), actor, instance.ID, true, false, false)
	if err != nil {
		t.Fatal(err)
	}
	task := docker.tasks[deployment.TaskID]
	task.Status, task.Error = "failed", "Docker state verification failed"
	docker.tasks[task.ID] = task
	degraded, err := service.GetInstance(context.Background(), actor, instance.ID)
	if err != nil || degraded.Status != coreapp.InstanceDegraded {
		t.Fatalf("failed uninstall task was projected as success: item=%+v err=%v", degraded, err)
	}
	docker.nextTask = "app-uninstall-retry-task"
	if _, _, err = service.Uninstall(context.Background(), actor, instance.ID, true, false, false); err != nil {
		t.Fatalf("terminal failed uninstall should be manually retryable: %v", err)
	}
	if len(docker.requests) != 2 {
		t.Fatalf("retry did not create a new explicit uninstall task: %+v", docker.requests)
	}
}

func TestComposeApplicationActionAlsoUsesTaskCenter(t *testing.T) {
	repository := coreapp.NewMemoryInstanceRepository()
	instance, err := repository.Create(context.Background(), coreapp.AppInstance{
		ID: "compose-action-task", TemplateID: "nginx", TemplateVersion: "1.27.1", HostID: "agent-host",
		Status: coreapp.InstanceRunning, RuntimeType: "docker-compose", ComposeFile: "/home/ubuntu/.local/share/server-panel/compose/app/compose.yaml",
	})
	if err != nil {
		t.Fatal(err)
	}
	docker := &dockerTaskRuntimeStub{nextTask: "compose-restart-task"}
	service := NewService(coreapp.NewOfficialTemplateRepository(), repository, coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "agent-host", Enabled: true}}, &appDeploymentStub{}, docker, nil)
	actor := hosts.User{ID: "admin", Role: "admin"}
	accepted, deployment, err := service.Action(context.Background(), actor, instance.ID, ActionInput{Action: "restart", Confirm: true})
	if err != nil || deployment.TaskID != "compose-restart-task" || deployment.Status != "queued" || accepted.Status != coreapp.InstanceRunning {
		t.Fatalf("Compose action was not durably accepted: instance=%+v deployment=%+v err=%v", accepted, deployment, err)
	}
	if len(docker.requests) != 1 || docker.requests[0].Action != "compose_restart" || docker.requests[0].ComposeFile != instance.ComposeFile {
		t.Fatalf("Compose restart bypassed the shared task executor: %+v", docker.requests)
	}
}

func TestOlderAppActionTaskDoesNotOverrideNewerLifecycle(t *testing.T) {
	ctx := context.Background()
	repository := coreapp.NewMemoryInstanceRepository()
	item, err := repository.Create(ctx, coreapp.AppInstance{
		ID: "compose-newer-lifecycle", TemplateID: "nginx", TemplateVersion: "1.27.1", HostID: "agent-host",
		Status: coreapp.InstanceRunning, RuntimeType: "docker-compose", ComposeFile: "/home/ubuntu/.local/share/server-panel/compose/app/compose.yaml",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = repository.AddDeployment(ctx, coreapp.AppDeployment{InstanceID: item.ID, TaskID: "old-action", Operation: "restart", Status: "success", CreatedAt: "2026-09-01T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	if _, err = repository.AddDeployment(ctx, coreapp.AppDeployment{InstanceID: item.ID, TaskID: "new-upgrade", Operation: "upgrade", Status: "running", CreatedAt: "2026-10-01T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	docker := &dockerTaskRuntimeStub{tasks: map[string]DockerMutationTask{"old-action": {ID: "old-action", UserID: "admin", HostID: "agent-host", Source: "docker", Status: "success"}}}
	service := NewService(coreapp.NewOfficialTemplateRepository(), repository, coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "agent-host", Enabled: true}}, &appDeploymentStub{}, docker, nil)
	updated, err := service.syncDockerActionTask(ctx, hosts.User{ID: "admin", Role: "admin"}, item)
	if err != nil || updated.Status != coreapp.InstanceRunning {
		t.Fatalf("stale action task overwrote newer app lifecycle: instance=%+v err=%v", updated, err)
	}
}

func TestActionRequiresConfirmation(t *testing.T) {
	service := NewService(coreapp.NewOfficialTemplateRepository(), coreapp.NewMemoryInstanceRepository(), coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "host-1", Enabled: true}}, &appDeploymentStub{env: coredeployment.Environment{}}, appDockerStub{}, nil)
	_, _, err := service.Action(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "missing", ActionInput{Action: "restart"})
	if err != coreapp.ErrConfirmation {
		t.Fatalf("err=%v", err)
	}
}

func TestGetInstanceDoesNotDereferenceTaskDuringUninstall(t *testing.T) {
	repository := coreapp.NewMemoryInstanceRepository()
	_, err := repository.Create(context.Background(), coreapp.AppInstance{
		ID:               "instance-uninstalling",
		TemplateID:       "nginx",
		TemplateVersion:  "1.27.1",
		HostID:           "host-1",
		Status:           coreapp.InstanceUninstalling,
		DeploymentTaskID: "task-already-removed",
		RuntimeType:      "docker-compose",
	})
	if err != nil {
		t.Fatal(err)
	}
	service := NewService(coreapp.NewOfficialTemplateRepository(), repository, coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "host-1", Enabled: true}}, &appDeploymentStub{env: coredeployment.Environment{}}, appDockerStub{}, nil)
	item, err := service.GetInstance(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "instance-uninstalling")
	if err != nil {
		t.Fatalf("uninstalling instance should remain readable after its task is gone: %v", err)
	}
	if item.Status != coreapp.InstanceUninstalling {
		t.Fatalf("status=%q", item.Status)
	}
}

func TestGetInstanceReconcilesDeploymentHistory(t *testing.T) {
	repository := coreapp.NewMemoryInstanceRepository()
	instance, err := repository.Create(context.Background(), coreapp.AppInstance{
		ID:               "instance-history",
		TemplateID:       "nginx",
		TemplateVersion:  "1.27.1",
		HostID:           "host-1",
		Status:           coreapp.InstanceInstalling,
		DeploymentTaskID: "task-completed",
		RuntimeType:      "docker-compose",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = repository.AddDeployment(context.Background(), coreapp.AppDeployment{InstanceID: instance.ID, TaskID: "task-completed", Operation: "install", Status: string(coredeployment.Checking)}); err != nil {
		t.Fatal(err)
	}
	deployment := &appDeploymentStub{env: coredeployment.Environment{}, task: coredeployment.Task{ID: "task-completed", Status: coredeployment.Completed}}
	service := NewService(coreapp.NewOfficialTemplateRepository(), repository, coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "host-1", Enabled: true}}, deployment, appDockerStub{}, nil)
	if _, err = service.GetInstance(context.Background(), hosts.User{ID: "admin", Role: "admin"}, instance.ID); err != nil {
		t.Fatal(err)
	}
	history, err := repository.ListDeployments(context.Background(), instance.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 1 || history[0].Status != string(coredeployment.Completed) {
		t.Fatalf("history=%+v", history)
	}
}

func TestAgentInstallUsesRootOwnedBrokerProjectData(t *testing.T) {
	deployment := &appDeploymentStub{env: coredeployment.Environment{DockerInstalled: true, DockerRunning: true, ComposeAvailable: true, ComposeCommand: "docker compose", DiskBytes: 8 << 30, MemoryBytes: 2 << 30, DirectConnection: false, OnlineKnown: true, Online: true}}
	workspace := &appManagedWorkspaceStub{roots: []coredeployment.HostManagedRoots{{Compose: "/home/ubuntu/.local/share/server-panel/compose", Applications: "/home/ubuntu/.local/share/server-panel/apps"}}}
	repository := coreapp.NewMemoryInstanceRepository()
	service := NewService(coreapp.NewOfficialTemplateRepository(), repository, coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "direct-host", Enabled: true, ConnectionMode: "agent"}}, deployment, appDockerStub{}, nil)
	service.Data = workspace
	instance, _, err := service.Install(context.Background(), hosts.User{ID: "admin", Role: "admin"}, InstallInput{TemplateID: "nginx", HostID: "direct-host", InstanceID: "acceptance-one", Confirm: true})
	if err != nil {
		t.Fatalf("Direct SSH install was rejected: %v", err)
	}
	if len(instance.Volumes) != 1 || instance.Volumes[0].StorageMode != coreapp.VolumeStorageBrokerProject || instance.Volumes[0].HostPath != "" {
		t.Fatalf("Direct application volume must be private to the managed broker project: %+v", instance.Volumes)
	}
	if !regexp.MustCompile(`^app-[a-f0-9]{28}$`).MatchString(instance.ComposeProject) {
		t.Fatalf("Direct app project name is not a stable broker-safe identifier: %q", instance.ComposeProject)
	}
	if len(workspace.dirs) != 0 {
		t.Fatalf("broker-managed app data must not create a parallel SFTP data directory: %v", workspace.dirs)
	}
	manifest, ok := coredeployment.Find("app-nginx")
	if !ok {
		t.Fatal("Nginx deployment manifest is missing")
	}
	payload, enabled, err := service.ManagedComposeProject(context.Background(), hosts.User{ID: "admin", Role: "admin"}, hosts.Host{ID: "direct-host", ConnectionMode: "agent"}, manifest, instance.DeploymentTaskID)
	if err != nil || !enabled {
		t.Fatalf("managed broker payload enabled=%v err=%v", enabled, err)
	}
	if payload.Name != instance.ComposeProject || !strings.Contains(string(payload.Content), "./files:/usr/share/nginx/html:ro") || strings.Contains(string(payload.Content), "/home/") {
		t.Fatalf("application payload did not use its stable private broker project: %+v\n%s", payload, payload.Content)
	}
	if payload.ExpectedExisting || payload.Files["index.html"] == "" || !strings.Contains(payload.Files["index.html"], "Server Panel") {
		t.Fatalf("fresh Nginx project must seed its private document root with a safe welcome page: %+v", payload)
	}
	if _, _, err := bindingsWithManagedRoot(coreapp.AppTemplate{ID: "nginx", Ports: []coreapp.PortSpec{{Name: "http", Protocol: "tcp", ContainerPort: 80, DefaultPort: 38080, Mutable: true}}, Volumes: []coreapp.VolumeSpec{{Name: "html", ContainerPath: "/usr/share/nginx/html", DefaultPath: "/opt/server-panel/apps/nginx/html", AllowedRoots: []string{"/opt/server-panel/apps"}, Persistent: true, Mutable: true}}}, nil, map[string]string{"html": "/home/ubuntu/.local/share/server-panel/apps/nginx/other/html"}, "/home/ubuntu/.local/share/server-panel/apps/nginx/acceptance-one"); err == nil {
		t.Fatal("Direct volume binding crossed into another instance's data directory")
	}
}

func TestAgentManagedComposeProjectPreservesBrokerOwnedFilesForExistingApp(t *testing.T) {
	ctx := context.Background()
	repository := coreapp.NewMemoryInstanceRepository()
	project := brokerProjectName("existing-nginx-app")
	instance, err := repository.Create(ctx, coreapp.AppInstance{
		ID: "existing-nginx-app", TemplateID: "nginx", TemplateVersion: "1.27.1", HostID: "direct-host",
		Status: coreapp.InstanceRunning, RuntimeType: "docker-compose", DeploymentTaskID: "existing-nginx-task", ComposeProject: project,
		Volumes: []coreapp.VolumeBinding{{Name: "html", ContainerPath: "/usr/share/nginx/html", Persistent: true, StorageMode: coreapp.VolumeStorageBrokerProject}},
	})
	if err != nil {
		t.Fatal(err)
	}
	userFiles := map[string]string{"index.html": "user managed content"}
	readOutput, err := json.Marshal(map[string]any{"composeContent": "services:\n  nginx:\n    image: public.ecr.aws/nginx/nginx:1.27.1\n", "projectFiles": userFiles})
	if err != nil {
		t.Fatal(err)
	}
	requests := []protocol.DockerRequest{}
	docker := appDockerStub{requests: &requests, responses: map[string][]protocol.DockerResponse{
		"project_read": {{Success: true, Output: string(readOutput)}},
	}}
	service := NewService(coreapp.NewOfficialTemplateRepository(), repository, coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "direct-host", Enabled: true, ConnectionMode: "agent"}}, &appDeploymentStub{}, docker, nil)
	manifest, ok := coredeployment.Find("app-nginx")
	if !ok {
		t.Fatal("Nginx deployment manifest is missing")
	}
	payload, enabled, err := service.ManagedComposeProject(ctx, hosts.User{ID: "admin", Role: "admin"}, hosts.Host{ID: "direct-host", ConnectionMode: "agent"}, manifest, instance.DeploymentTaskID)
	if err != nil || !enabled {
		t.Fatalf("existing managed broker project enabled=%v err=%v", enabled, err)
	}
	if !payload.ExpectedExisting || payload.Files["index.html"] != userFiles["index.html"] {
		t.Fatalf("existing broker-owned project files were not preserved: %+v", payload)
	}
	if len(requests) != 1 || requests[0].Action != "project_read" || requests[0].ProjectName != project {
		t.Fatalf("existing project files were not read through the authorized broker action: %+v", requests)
	}
	if _, enabled, readErr := service.ManagedComposeProject(ctx, hosts.User{ID: "admin", Role: "admin"}, hosts.Host{ID: "direct-host", ConnectionMode: "agent"}, manifest, instance.DeploymentTaskID); enabled || readErr == nil {
		t.Fatalf("an unreadable existing project must fail closed instead of replacing its files: enabled=%v err=%v", enabled, readErr)
	}
}

func TestPreflightBlocksManagedProjectPolicyBelowApplicationResourceBoundsAgent(t *testing.T) {
	deployment := &appDeploymentStub{env: coredeployment.Environment{
		DirectConnection: false, OnlineKnown: true, Online: true,
		DockerInstalled: true, DockerRunning: true, ComposeAvailable: true,
		ComposeCommand: "docker compose", Architecture: "amd64",
		DiskBytes: 8 << 30, MemoryBytes: 2 << 30,
		Capabilities: []string{"docker_management", "docker_compose"},
	}}
	docker := appDockerStub{responses: map[string][]protocol.DockerResponse{
		"project_policy_get": {{Success: true, Output: `{"images":["public.ecr.aws/nginx/nginx:1.27.1"],"portMin":10240,"portMax":60000,"cpuMilli":100,"memoryMiB":64}`}},
	}}
	service := NewService(coreapp.NewOfficialTemplateRepository(), coreapp.NewMemoryInstanceRepository(), coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "direct-host", Enabled: true, ConnectionMode: "agent"}}, deployment, docker, nil)
	result, err := service.Preflight(context.Background(), hosts.User{ID: "operator", Role: "operator"}, "nginx", "direct-host", map[string]int{"http": 38080})
	if err != nil {
		t.Fatal(err)
	}
	if result.CanInstall || result.Status != "BLOCKED" || !containsString(result.Errors, "Docker 管理策略资源上限低于此应用所需限制") {
		t.Fatalf("preflight did not explain the insufficient broker resource policy: %+v", result)
	}
}

func TestAgentInstallFailsClosedWithoutManagedProjectAuthorization(t *testing.T) {
	deployment := &appDeploymentStub{env: coredeployment.Environment{DockerInstalled: true, DockerRunning: true, ComposeAvailable: true}}
	docker := appDockerStub{errors: map[string][]error{"project_policy_get": {hosts.ErrDenied, hosts.ErrDenied}}}
	repository := coreapp.NewMemoryInstanceRepository()
	service := NewService(coreapp.NewOfficialTemplateRepository(), repository, coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "agent-host", Enabled: true, ConnectionMode: "agent"}}, deployment, docker, nil)
	workspace := &appManagedWorkspaceStub{}
	service.Data = workspace
	if _, _, err := service.Install(context.Background(), hosts.User{ID: "admin", Role: "admin"}, InstallInput{TemplateID: "nginx", HostID: "agent-host", InstanceID: "denied-instance", Confirm: true}); err == nil {
		t.Fatal("Agent install accepted an unauthorized project broker")
	}
	if deployment.task.ID != "" || len(workspace.dirs) != 0 {
		t.Fatal("denied broker fell back to a filesystem workspace or accepted a deployment")
	}
}
