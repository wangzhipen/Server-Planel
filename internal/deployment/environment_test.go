package deployment

import (
	"context"
	"errors"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type environmentAgentSource struct {
	record agent.Record
}

func (s environmentAgentSource) ByHost(context.Context, string) (agent.Record, error) {
	return s.record, nil
}

type environmentDockerSource struct {
	request protocol.DockerRequest
	result  protocol.DockerResponse
	err     error
}

func (s *environmentDockerSource) ValidateRequest(request protocol.DockerRequest) error {
	s.request = request
	return nil
}

func (s *environmentDockerSource) Execute(context.Context, hosts.User, string, protocol.DockerRequest) (protocol.DockerResponse, error) {
	if s.err != nil {
		return protocol.DockerResponse{}, s.err
	}
	if s.result.Success {
		return s.result, nil
	}
	return protocol.DockerResponse{Success: true, Status: protocol.DockerStatus{Installed: true, Version: "1.13.1"}}, nil
}

func TestAgentEnvironmentDetectorRecognizesDockerManagementCapability(t *testing.T) {
	docker := &environmentDockerSource{}
	detector := AgentEnvironmentDetector{
		Agents: environmentAgentSource{record: agent.Record{Identity: protocol.Identity{
			OS: "CentOS Linux", OSVersion: "7", Capabilities: []string{"docker_management"},
		}}},
		Docker: docker,
	}

	environment, err := detector.Detect(context.Background(), hosts.User{ID: "admin", Role: "admin"}, hosts.Host{ID: "host-1", OS: "centos", ConnectionMode: "agent"})
	if err != nil {
		t.Fatalf("Detect() error = %v", err)
	}
	if !environment.DockerInstalled || environment.DockerVersion != "1.13.1" {
		t.Fatalf("unexpected Docker environment: %+v", environment)
	}
	if docker.request.Action != "status" {
		t.Fatalf("Docker probe action = %q, want status", docker.request.Action)
	}
}

func TestEnvironmentResourceProbeUsesAuthorizedTargetAndDoesNotMaskFailure(t *testing.T) {
	d := AgentEnvironmentDetector{Resources: func(_ context.Context, actor hosts.User, host hosts.Host) (int64, int64, error) {
		if actor.ID != "member" || host.ID != "target" {
			t.Fatal("probe lost actor or target")
		}
		return 700 << 20, 300 << 20, nil
	}}
	env, err := d.Detect(context.Background(), hosts.User{ID: "member"}, hosts.Host{ID: "target", ConnectionMode: "direct"})
	if err != nil || env.DiskBytes != 700<<20 || env.MemoryBytes != 300<<20 {
		t.Fatalf("resource facts lost: %+v err=%v", env, err)
	}
	d.Resources = func(context.Context, hosts.User, hosts.Host) (int64, int64, error) {
		return 999, 999, errors.New("permission denied")
	}
	env, err = d.Detect(context.Background(), hosts.User{}, hosts.Host{ConnectionMode: "direct"})
	if err != nil || env.DiskBytes != 0 || env.MemoryBytes != 0 {
		t.Fatalf("failed probe approved cached capacity: %+v %v", env, err)
	}
}

func TestEnvironmentDetectorReadsDirectDockerWithoutRequiringAgent(t *testing.T) {
	docker := &environmentDockerSource{result: protocol.DockerResponse{Success: true, Status: protocol.DockerStatus{
		Installed: true, Running: true, Version: "27.1", ComposeVersion: "Docker Compose version v2.30.0",
	}}}
	detector := AgentEnvironmentDetector{Docker: docker}
	environment, err := detector.Detect(context.Background(), hosts.User{ID: "admin", Role: "admin"}, hosts.Host{
		ID: "direct-host", OS: "Ubuntu 24.04", ConnectionMode: "direct",
	})
	if err != nil {
		t.Fatalf("Detect() error = %v", err)
	}
	if !environment.DockerInstalled || !environment.DockerRunning || !environment.ComposeAvailable || environment.DockerVersion != "27.1" {
		t.Fatalf("direct Docker status was not reflected: %+v", environment)
	}
	if !environment.OnlineKnown || !environment.Online || !environment.DirectConnection {
		t.Fatalf("successful Direct status probe was not used as live connection evidence: %+v", environment)
	}
	if environment.OS != "ubuntu" || environment.PackageManager != "apt" {
		t.Fatalf("direct host identity was not normalized: %+v", environment)
	}
	if docker.request.Action != "status" {
		t.Fatalf("Docker probe action = %q, want status", docker.request.Action)
	}
}

func TestDirectEnvironmentReportsUnreachableSSHSeparatelyFromDockerState(t *testing.T) {
	detector := AgentEnvironmentDetector{Docker: &environmentDockerSource{err: errors.New("connection refused")}}
	environment, err := detector.Detect(context.Background(), hosts.User{ID: "admin", Role: "admin"}, hosts.Host{
		ID: "direct-host", OS: "Ubuntu 24.04", ConnectionMode: "direct",
	})
	if err != nil {
		t.Fatalf("Detect() should return structured availability, got error %v", err)
	}
	if !environment.OnlineKnown || environment.Online || environment.DockerInstalled {
		t.Fatalf("unreachable Direct host was not represented accurately: %+v", environment)
	}
}

func TestDirectFileWorkspaceAcceptsOnlyServerOwnedDescendantPaths(t *testing.T) {
	workspace := &DirectFileWorkspace{Roots: []string{"/opt/server-panel/compose", "/opt/server-panel/apps"}}
	for _, candidate := range []string{
		"/opt/server-panel/compose/deployments/task-1/compose.yaml",
		"/opt/server-panel/apps/nginx/data",
	} {
		if _, err := workspace.checkedPath(candidate, true); err != nil {
			t.Errorf("checkedPath(%q): %v", candidate, err)
		}
	}
	for _, candidate := range []string{
		"/opt/server-panel/compose",
		"/opt/server-panel/compose/../etc/passwd",
		"/etc/passwd",
		"relative/path",
	} {
		if _, err := workspace.checkedPath(candidate, true); err == nil {
			t.Errorf("checkedPath(%q) unexpectedly accepted", candidate)
		}
	}
}

func TestManagedRootsFromHomeUsesOnlyAuthenticatedHomeAndRejectsTraversal(t *testing.T) {
	roots, err := managedRootsFromHome("/home/ubuntu")
	if err != nil {
		t.Fatal(err)
	}
	if roots.Compose != "/home/ubuntu/.local/share/server-panel/compose" || roots.Applications != "/home/ubuntu/.local/share/server-panel/apps" {
		t.Fatalf("managed roots = %+v", roots)
	}
	for _, home := range []string{"/", "relative/home", "/home/../etc", "/home/user/.."} {
		if _, err := managedRootsFromHome(home); err == nil {
			t.Errorf("managedRootsFromHome(%q) accepted an unsafe home", home)
		}
	}
	if _, err := checkedDirectPath(roots.Compose+"/deployments/task/compose.yaml", true, []string{roots.Compose}); err != nil {
		t.Fatalf("managed compose descendant rejected: %v", err)
	}
	for _, candidate := range []string{roots.Compose, roots.Compose + "/../apps/secret.yml", "/home/ubuntu/.ssh/authorized_keys"} {
		if _, err := checkedDirectPath(candidate, true, []string{roots.Compose}); err == nil {
			t.Errorf("checkedDirectPath(%q) accepted an unsafe path", candidate)
		}
	}
}

func TestDeploymentPrerequisiteResolverMarksComposeInstallable(t *testing.T) {
	manifest, ok := Find("compose-demo-agent")
	if !ok {
		t.Fatal("compose manifest is missing")
	}
	result := (DeploymentPrerequisiteResolver{}).Resolve(manifest, Environment{
		OS: "centos", PackageManager: "yum", DockerInstalled: true, DockerRunning: true,
	})
	if result.Available || len(result.Missing) != 1 || result.Missing[0] != "docker_compose" || len(result.Installable) != 1 || result.Installable[0] != "docker_compose" {
		t.Fatalf("unexpected prerequisite result: %+v", result)
	}
}

func TestDeploymentPrerequisiteResolverRejectsUnsupportedHost(t *testing.T) {
	manifest, ok := Find("compose-demo-agent")
	if !ok {
		t.Fatal("compose manifest is missing")
	}
	result := (DeploymentPrerequisiteResolver{}).Resolve(manifest, Environment{OS: "alpine", PackageManager: "apk", DockerInstalled: true, DockerRunning: true, ComposeAvailable: true})
	if result.Available || len(result.Unsupported) != 2 || result.Reason == "" {
		t.Fatalf("unsupported host was not rejected: %+v", result)
	}
}
