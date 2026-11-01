package appcenter

import (
	"context"
	"encoding/json"
	"testing"

	coreapp "github.com/dapenginfo/server-panel-v4/internal/appcenter"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	coredeployment "github.com/dapenginfo/server-panel-v4/internal/deployment"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// A fresh Agent's policy approves only alpine and busybox; an admin must still
// be able to install an official template on it.
const freshPolicy = `{"images":["alpine:3.20","busybox:1.36"],"portMin":10240,"portMax":60000,"cpuMilli":500,"memoryMiB":256}`

func templatePolicyService(requests *[]protocol.DockerRequest, policy string) *Service {
	deployment := &appDeploymentStub{env: coredeployment.Environment{OnlineKnown: true, Online: true, DockerInstalled: true, DockerRunning: true, ComposeAvailable: true, ComposeCommand: "docker compose", Architecture: "amd64", DiskBytes: 8 << 30, MemoryBytes: 2 << 30, Capabilities: []string{"docker_management", "docker_compose"}}}
	docker := appDockerStub{requests: requests, responses: map[string][]protocol.DockerResponse{"project_policy_get": {{Success: true, Output: policy}, {Success: true, Output: policy}, {Success: true, Output: policy}}}}
	return NewService(coreapp.NewOfficialTemplateRepository(), coreapp.NewMemoryInstanceRepository(), coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "agent-host", Enabled: true, ConnectionMode: "agent"}}, deployment, docker, nil)
}

func TestAdminPreflightOfOfficialTemplatePassesOnFreshPolicy(t *testing.T) {
	var requests []protocol.DockerRequest
	result, err := templatePolicyService(&requests, freshPolicy).Preflight(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "postgresql", "agent-host", map[string]int{"postgres": 5432})
	if err != nil || !result.CanInstall {
		t.Fatalf("preflight: %+v %v", result, err)
	}
	for _, request := range requests {
		if request.Action == "project_policy_set" {
			t.Fatal("a preflight must not change anything")
		}
	}
}

func TestPreflightKeepsPortsBelowThePolicyFloorBlocked(t *testing.T) {
	var requests []protocol.DockerRequest
	result, err := templatePolicyService(&requests, freshPolicy).Preflight(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "nginx", "agent-host", map[string]int{"http": 80})
	if err != nil || result.CanInstall {
		t.Fatalf("a privileged port cannot be approved: %+v %v", result, err)
	}
}

func TestAdminInstallRecordsTheTemplateInTheHostPolicy(t *testing.T) {
	var requests []protocol.DockerRequest
	service := templatePolicyService(&requests, freshPolicy)
	service.Data = &appManagedWorkspaceStub{}
	if _, _, err := service.Install(context.Background(), hosts.User{ID: "admin", Role: "admin"}, InstallInput{TemplateID: "redis", HostID: "agent-host", InstanceID: "policy-one", Ports: map[string]int{"redis": 6379}, Values: map[string]any{"password": "test-value"}, Confirm: true}); err != nil {
		t.Fatal(err)
	}
	var set *protocol.DockerRequest
	for index := range requests {
		if requests[index].Action == "project_policy_set" {
			set = &requests[index]
			break
		}
	}
	if set == nil || !set.Confirm {
		t.Fatalf("the policy was not updated: %+v", requests)
	}
	var stored managedProjectPolicyProbe
	if err := json.Unmarshal([]byte(set.BrokerPolicy), &stored); err != nil {
		t.Fatal(err)
	}
	if !containsFold(stored.Images, "redis:7.4") || !containsFold(stored.Images, "alpine:3.20") || stored.PortMin != 6379 || stored.PortMax != 60000 {
		t.Fatalf("policy = %+v", stored)
	}
}

func TestPolicyGrowsToWhatTheTemplateNeeds(t *testing.T) {
	policy := managedProjectPolicyProbe{Images: []string{"alpine:3.20"}, PortMin: 10240, PortMax: 60000, CPUMilli: 100, MemoryMiB: 256}
	wanted, changes := policy.withTemplate("postgres:16", 500, 512, []coreapp.PortBinding{{HostPort: 5432}})
	if !changes || wanted.CPUMilli != 500 || wanted.MemoryMiB != 512 || wanted.PortMin != 5432 || len(wanted.Images) != 2 || len(policy.Images) != 1 {
		t.Fatalf("wanted = %+v, policy = %+v", wanted, policy)
	}
}

// The broker holds all of a host's projects to one policy, so a second app
// needs room for both.
func TestPolicyCoversEveryApplicationOnTheHost(t *testing.T) {
	var requests []protocol.DockerRequest
	service := templatePolicyService(&requests, `{"images":["redis:7.4"],"portMin":1024,"portMax":60000,"cpuMilli":500,"memoryMiB":256}`)
	service.Data = &appManagedWorkspaceStub{}
	ctx := context.Background()
	if _, err := service.Instances.Create(ctx, coreapp.AppInstance{ID: "redis-one", TemplateID: "redis", HostID: "agent-host", Status: coreapp.InstanceRunning, Name: "Redis"}); err != nil {
		t.Fatal(err)
	}
	if cpu, memory := service.projectCommitment(ctx, "agent-host", "nginx"); cpu != 500 || memory != 384 {
		t.Fatalf("commitment = %d, %d", cpu, memory)
	}
	if _, memory := service.projectCommitment(ctx, "other-host", "nginx"); memory != 128 {
		t.Fatalf("another host's apps counted: %d", memory)
	}
}

func TestPreflightStopsWhenTheHostsApplicationsExceedTheBrokerCeiling(t *testing.T) {
	var requests []protocol.DockerRequest
	service := templatePolicyService(&requests, freshPolicy)
	ctx := context.Background()
	for _, id := range []string{"pg-one", "pg-two"} {
		if _, err := service.Instances.Create(ctx, coreapp.AppInstance{ID: id, TemplateID: "postgresql", HostID: "agent-host", Status: coreapp.InstanceRunning, Name: "PostgreSQL"}); err != nil {
			t.Fatal(err)
		}
	}
	result, err := service.Preflight(ctx, hosts.User{ID: "admin", Role: "admin"}, "redis", "agent-host", map[string]int{"redis": 16379})
	if err != nil || result.CanInstall {
		t.Fatalf("preflight: %+v %v", result, err)
	}
}

func TestInstallLeavesAPolicyThatAlreadyFitsAlone(t *testing.T) {
	policy := managedProjectPolicyProbe{Images: []string{"redis:7.4"}, PortMin: 1024, PortMax: 60000, CPUMilli: 500, MemoryMiB: 256}
	if _, changes := policy.withTemplate("redis:7.4", 300, 256, []coreapp.PortBinding{{HostPort: 16379}}); changes {
		t.Fatal("nothing should change")
	}
}
