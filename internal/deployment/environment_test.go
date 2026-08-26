package deployment

import (
	"context"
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
}

func (s *environmentDockerSource) ValidateRequest(request protocol.DockerRequest) error {
	s.request = request
	return nil
}

func (s *environmentDockerSource) Execute(context.Context, hosts.User, string, protocol.DockerRequest) (protocol.DockerResponse, error) {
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
