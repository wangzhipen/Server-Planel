package dockerbroker

import (
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	dockerpolicy "github.com/dapenginfo/server-panel-v4/internal/docker"
)

func TestPolicyLimitsWritesToManagedAcceptanceContainers(t *testing.T) {
	allowed := []protocol.DockerRequest{
		{Action: "status"},
		{Action: "containers"},
		{Action: "inspect", ContainerID: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"},
		{Action: "create", Confirm: true, ContainerName: dockerpolicy.AcceptanceContainerPrefix + "smoke", ImageRef: "alpine:3.20", CommandProfile: dockerpolicy.AcceptanceCommandProfile, CPUMilli: 100, MemoryMiB: 128},
		{Action: "create", Confirm: true, ContainerName: dockerpolicy.AcceptanceContainerPrefix + "cached", ImageRef: "docker.m.daocloud.io/library/nginx:1.13.12-alpine", CommandProfile: dockerpolicy.AcceptanceCommandProfile, CPUMilli: 100, MemoryMiB: 128},
		{Action: "start", Confirm: true, ContainerID: "0123456789abcdef01234567"},
		{Action: "restart", Confirm: true, ContainerID: "panel-app-web"},
	}
	for _, request := range allowed {
		if err := ValidateRequest(request); err != nil {
			t.Errorf("allowed %+v: %v", request, err)
		}
	}
	denied := []protocol.DockerRequest{
		{Action: "create", Confirm: true, ContainerName: "business-db", ImageRef: "redis:7-alpine", CommandProfile: dockerpolicy.AcceptanceCommandProfile, CPUMilli: 100, MemoryMiB: 128},
		{Action: "create", Confirm: true, ContainerName: dockerpolicy.AcceptanceContainerPrefix + "unsafe", ImageRef: "redis:7-alpine", CommandProfile: dockerpolicy.AcceptanceCommandProfile, CPUMilli: 5000, MemoryMiB: 128},
		{Action: "create", Confirm: true, ContainerName: dockerpolicy.AcceptanceContainerPrefix + "not-approved", ImageRef: "attacker.example/tool:latest", CommandProfile: dockerpolicy.AcceptanceCommandProfile, CPUMilli: 100, MemoryMiB: 128},
		{Action: "create", Confirm: true, ContainerName: dockerpolicy.AcceptanceContainerPrefix + "mutable", ImageRef: "docker.m.daocloud.io/library/nginx:latest", CommandProfile: dockerpolicy.AcceptanceCommandProfile, CPUMilli: 100, MemoryMiB: 128},
		{Action: "start", Confirm: true, ContainerID: "bad;name"},
		{Action: "remove", Confirm: false, ContainerID: "0123456789abcdef01234567"},
		{Action: "compose_up", Confirm: true, ComposeFile: "/opt/server-panel/compose/project.yml"},
		{Action: "image_remove", Confirm: true, ImageID: "sha256:0123456789abcdef"},
	}
	for _, request := range denied {
		if err := ValidateRequest(request); err == nil {
			t.Errorf("unsafe request allowed: %+v", request)
		}
	}
}
